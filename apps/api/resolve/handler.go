package resolve

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
	"github.com/webdevshayan/entityflow/apps/api/leads"
)

// maxBodyBytes caps the request body read.
const maxBodyBytes = 1 << 20

// similarityThreshold is the pre-score above which a pair goes to the LLM.
const similarityThreshold = 0.8

// resolveHandler carries the dependencies shared by the resolve endpoints.
type resolveHandler struct {
	store    leads.Store
	provider Provider
	logger   *log.Logger
}

// NewHandler mounts POST /api/resolve. It must sit behind auth.RequireAuth:
// the handler reads the verified JWT sub as the tenant. The BYOK key comes
// from X-LLM-API-Key per request and is never persisted.
func NewHandler(store leads.Store, provider Provider, logger *log.Logger) http.Handler {
	h := &resolveHandler{store: store, provider: provider, logger: logger}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/resolve", h.handleResolve)

	return mux
}

// entity is one clustered company in the 200 response.
type entity struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	LeadIDs    []string `json:"lead_ids"`
	Confidence float64  `json:"confidence"`
}

// handleResolve clusters the requested tenant leads into entities.
//
// Response shapes:
//
//	200 {"entities":[{"id":"ent_..","name":..,"lead_ids":[..],"confidence":0.93}]}
//	401 {"error":"byok_key_required"}          — no X-LLM-API-Key header
//	402 {"error":"provider_key_rejected","message":"..redacted.."}
//	422 {"error":"empty_request"}              — no lead_ids at all
//	422 {"error":"no_candidates"}              — fewer than 2 tenant leads
//	502 {"error":"provider_unavailable"}       — provider 5xx/timeout/bad verdict
func (h *resolveHandler) handleResolve(w http.ResponseWriter, r *http.Request) {
	apiKey := strings.TrimSpace(r.Header.Get("X-LLM-API-Key"))
	if apiKey == "" {
		httputil.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "byok_key_required"})
		return
	}

	var req struct {
		LeadIDs []string `json:"lead_ids"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes)).Decode(&req); err != nil || len(req.LeadIDs) == 0 {
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "empty_request"})
		return
	}

	tenant := auth.Subject(r.Context())
	seeded := make([]leads.Lead, 0, len(req.LeadIDs))
	seen := map[string]bool{}
	for _, id := range req.LeadIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		lead, err := h.store.Get(tenant, id)
		if err != nil {
			continue // unknown or foreign id: dropped, never adjudicated
		}
		seeded = append(seeded, lead)
	}
	if len(seeded) < 2 {
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "no_candidates"})
		return
	}

	entities, err := h.cluster(r.Context(), apiKey, seeded)
	if err != nil {
		h.writeProviderError(w, err, apiKey)
		return
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{"entities": entities})
}

// writeProviderError maps provider failures to their envelopes. Every
// message is redacted with the request's key before it reaches a response
// body or a log line.
func (h *resolveHandler) writeProviderError(w http.ResponseWriter, err error, apiKey string) {
	var rejected *KeyRejectedError
	if errors.As(err, &rejected) {
		h.logger.Printf("resolve: provider rejected the user key")
		httputil.WriteJSON(w, http.StatusPaymentRequired, map[string]string{
			"error":   "provider_key_rejected",
			"message": redact(rejected.Message, apiKey),
		})
		return
	}
	h.logger.Printf("resolve: provider unavailable: %s", redact(err.Error(), apiKey))
	httputil.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": "provider_unavailable"})
}

// cluster runs the pipeline: blocking by normalized name, pairwise
// similarity pre-scoring, LLM adjudication of the surviving pairs, then
// union into entities. Provider failures abort with the typed error.
func (h *resolveHandler) cluster(ctx context.Context, apiKey string, group []leads.Lead) ([]entity, error) {
	parent := make([]int, len(group))
	for i := range parent {
		parent[i] = i
	}
	mergeConfidence := make([]float64, len(group))

	blocks := map[string][]int{}
	for i, lead := range group {
		key := blockKey(lead.Name)
		blocks[key] = append(blocks[key], i)
	}

	for _, indexes := range blocks {
		for a := 0; a < len(indexes); a++ {
			for b := a + 1; b < len(indexes); b++ {
				leftIdx, rightIdx := indexes[a], indexes[b]
				leftKey, rightKey := blockKey(group[leftIdx].Name), blockKey(group[rightIdx].Name)
				if similarity(leftKey, rightKey) < similarityThreshold {
					continue
				}
				verdict, err := h.provider.Adjudicate(ctx, apiKey, leadRef(group[leftIdx]), leadRef(group[rightIdx]))
				if err != nil {
					return nil, err
				}
				if !verdict.Duplicate {
					continue
				}
				root := union(parent, leftIdx, rightIdx)
				if mergeConfidence[root] == 0 || verdict.Confidence < mergeConfidence[root] {
					mergeConfidence[root] = verdict.Confidence
				}
			}
		}
	}

	groups := map[int][]int{}
	for i := range group {
		root := find(parent, i)
		groups[root] = append(groups[root], i)
	}

	entities := make([]entity, 0, len(groups))
	for _, indexes := range groups {
		sort.Ints(indexes)
		ids := make([]string, len(indexes))
		for i, idx := range indexes {
			ids[i] = group[idx].ID
		}
		sort.Strings(ids)

		confidence := 1.0
		if len(indexes) > 1 {
			confidence = mergeConfidence[find(parent, indexes[0])]
		}
		entities = append(entities, entity{
			ID:         entityID(ids),
			Name:       group[indexes[0]].Name,
			LeadIDs:    ids,
			Confidence: confidence,
		})
	}
	sort.Slice(entities, func(i, j int) bool { return entities[i].ID < entities[j].ID })

	return entities, nil
}

// blockKey is the deterministic blocking key: lowercased alphanumeric run of
// the name, so "Acme Corp." and "Acme Corp" land in the same block.
func blockKey(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}

	return b.String()
}

// similarity is 1 - normalized Levenshtein distance on the blocking keys.
func similarity(a, b string) float64 {
	if a == b {
		return 1
	}
	long := len(a)
	if len(b) > long {
		long = len(b)
	}
	if long == 0 {
		return 1
	}

	return 1 - float64(levenshtein(a, b))/float64(long)
}

// levenshtein is the classic single-row edit-distance DP.
func levenshtein(a, b string) int {
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		curr[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			curr[j] = min(prev[j]+1, min(curr[j-1]+1, prev[j-1]+cost))
		}
		prev, curr = curr, prev
	}

	return prev[len(b)]
}

// leadRef projects a stored lead to its provider-facing fields.
func leadRef(lead leads.Lead) LeadRef {
	return LeadRef{Name: strings.TrimSpace(lead.Name), Company: strings.TrimSpace(lead.Company), Email: strings.TrimSpace(lead.Email)}
}

// entityID is a deterministic content id for a cluster.
func entityID(sortedLeadIDs []string) string {
	sum := sha256.Sum256([]byte(strings.Join(sortedLeadIDs, ",")))

	return "ent_" + hex.EncodeToString(sum[:])[:12]
}

func find(parent []int, i int) int {
	for parent[i] != i {
		parent[i] = parent[parent[i]]
		i = parent[i]
	}

	return i
}

func union(parent []int, a, b int) int {
	ra, rb := find(parent, a), find(parent, b)
	if ra == rb {
		return ra
	}
	if ra < rb {
		parent[rb] = ra

		return ra
	}
	parent[ra] = rb

	return rb
}

// redact masks every occurrence of the user's key in a string destined for
// logs, metrics or error bodies.
func redact(s, secret string) string {
	if secret == "" {
		return s
	}

	return strings.ReplaceAll(s, secret, "[redacted]")
}
