package resolve

import (
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"sort"
	"strings"
	"unicode"

	"github.com/webdevshayan/entityflow/apps/api/auth"
	"github.com/webdevshayan/entityflow/apps/api/internal/httputil"
	"github.com/webdevshayan/entityflow/apps/api/leads"
)

// preScoreThreshold is the bigram similarity at or above which two leads
// become a candidate pair for LLM adjudication. It is deliberately loose:
// deterministic blocking must not miss likely duplicates, while clearly
// distinct names score far below it and never reach the provider.
const preScoreThreshold = 0.6

// maxResolveLeads caps how many tenant leads one resolution may consider so
// a huge tenant cannot turn one request into an unbounded pipeline. Leads
// past the cap are left untouched this round.
const (
	maxResolveLeads = 1000
	leadsPageSize   = 100
)

// singletonConfidence marks entities that stand for exactly one lead: the
// trivial cluster represents itself perfectly.
const singletonConfidence = 1.0

// entity is one deduplicated cluster in the response envelope. Merges are a
// proposal only — persisting a merge stays a human decision handled by the
// web UI (issue #10).
type entity struct {
	Confidence float64      `json:"confidence"`
	Leads      []leads.Lead `json:"leads"`
}

// resolveHandler carries the dependencies shared by the endpoint.
type resolveHandler struct {
	store    leads.Store
	provider Provider
}

// NewHandler mounts POST /api/resolve. It must sit behind auth.RequireAuth:
// the handler reads the verified JWT sub as the tenant id.
func NewHandler(store leads.Store, provider Provider) http.Handler {
	h := &resolveHandler{store: store, provider: provider}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/resolve", h.handleResolve)

	return mux
}

// handleResolve runs blocking -> similarity pre-scoring -> LLM adjudication
// and answers with the proposed entities. The user's key is read once from
// the header, kept local, and every log/error path flows through redact.
func (h *resolveHandler) handleResolve(w http.ResponseWriter, r *http.Request) {
	apiKey := r.Header.Get("X-LLM-API-Key")
	if strings.TrimSpace(apiKey) == "" {
		httputil.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "byok_key_required"})
		return
	}

	tenantLeads, err := h.allTenantLeads(auth.Subject(r.Context()))
	if err != nil {
		// Log stays static by design (gosec G706): the tainted detail goes to
		// the caller in the error envelope instead, already redacted.
		log.Printf("resolve: load leads failed")
		httputil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "resolve_failed"})
		return
	}
	if len(tenantLeads) < 2 {
		httputil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "no_candidates"})
		return
	}

	entities := make([]entity, 0, len(tenantLeads))
	inCluster := make([]bool, len(tenantLeads))
	for _, cluster := range candidateClusters(tenantLeads) {
		members := clusterMembers(tenantLeads, cluster)
		verdict, err := h.provider.Adjudicate(r.Context(), buildPrompt(members), apiKey)
		if err != nil {
			// Log stays static by design (gosec G706): the provider's message
			// reaches the key's owner in the redacted response envelope.
			log.Printf("resolve: provider adjudication failed")
			writeProviderError(w, apiKey, err)
			return
		}

		for _, idx := range cluster {
			inCluster[idx] = true
		}
		if verdict.Merge {
			entities = append(entities, entity{Confidence: clamp01(verdict.Confidence), Leads: members})
			continue
		}
		// The LLM vetoed the merge: every member stands alone.
		for _, member := range members {
			entities = append(entities, entity{Confidence: singletonConfidence, Leads: []leads.Lead{member}})
		}
	}
	for i, lead := range tenantLeads {
		if !inCluster[i] {
			entities = append(entities, entity{Confidence: singletonConfidence, Leads: []leads.Lead{lead}})
		}
	}

	httputil.WriteJSON(w, http.StatusOK, map[string]any{"entities": entities})
	// Metrics hook: when counters land they must run the same redact wrapper
	// before any label or message derived from user input is attached.
	log.Printf("resolve: tenant leads=%d entities=%d", len(tenantLeads), len(entities))
}

// writeProviderError maps a provider failure to the BYOK envelope: a
// rejected user key is 402 with the provider's message redacted, everything
// else is 502 provider_unavailable.
func writeProviderError(w http.ResponseWriter, apiKey string, err error) {
	var perr *ProviderError
	if errors.As(err, &perr) && errors.Is(perr.Kind, ErrKeyRejected) {
		httputil.WriteJSON(w, http.StatusPaymentRequired, map[string]string{
			"error":   "byok_key_rejected",
			"message": redact(perr.Message, apiKey),
		})
		return
	}

	httputil.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": "provider_unavailable"})
}

// allTenantLeads pages through the tenant's leads (newest first) up to the
// hard cap, so resolution scope is bounded no matter how the store grows.
func (h *resolveHandler) allTenantLeads(tenantID string) ([]leads.Lead, error) {
	var all []leads.Lead
	for page := 1; len(all) < maxResolveLeads; page++ {
		items, total, err := h.store.List(tenantID, page, leadsPageSize)
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		if len(items) == 0 || len(all) >= total {
			break
		}
	}
	if len(all) > maxResolveLeads {
		all = all[:maxResolveLeads]
	}

	return all, nil
}

// candidateClusters groups indices of leads whose normalized name+company
// keys score at or above preScoreThreshold into connected components of at
// least two members (union-find). Clusters are ordered by their first member
// so the response is deterministic for identical data.
func candidateClusters(tenantLeads []leads.Lead) [][]int {
	parent := make([]int, len(tenantLeads))
	for i := range parent {
		parent[i] = i
	}
	find := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	union := func(a, b int) { parent[find(a)] = find(b) }

	keys := make([]string, len(tenantLeads))
	for i, lead := range tenantLeads {
		keys[i] = normalizeName(lead.Name) + " " + normalizeName(lead.Company)
	}
	for i := range tenantLeads {
		for j := i + 1; j < len(tenantLeads); j++ {
			if bigramJaccard(keys[i], keys[j]) >= preScoreThreshold {
				union(i, j)
			}
		}
	}

	groups := map[int][]int{}
	for i := range tenantLeads {
		root := find(i)
		groups[root] = append(groups[root], i)
	}

	clusters := [][]int{}
	for _, members := range groups {
		if len(members) >= 2 {
			clusters = append(clusters, members)
		}
	}
	sort.Slice(clusters, func(a, b int) bool { return clusters[a][0] < clusters[b][0] })

	return clusters
}

// clusterMembers resolves index groups back to lead records.
func clusterMembers(tenantLeads []leads.Lead, cluster []int) []leads.Lead {
	members := make([]leads.Lead, 0, len(cluster))
	for _, idx := range cluster {
		members = append(members, tenantLeads[idx])
	}

	return members
}

// buildPrompt renders one candidate cluster as a deterministic adjudication
// prompt. It exposes only the lead fields the LLM may compare — never the
// API key, the tenant id or the store internals.
func buildPrompt(cluster []leads.Lead) string {
	var b strings.Builder
	b.WriteString("You are a CRM deduplication adjudicator. Decide whether the following leads refer to the same real-world entity.\n")
	b.WriteString(`Reply with STRICT JSON only: {"merge": true|false, "confidence": <number 0..1>}` + "\n\nLeads:\n")
	for i, lead := range cluster {
		fmt.Fprintf(&b, "%d. name=%q company=%q email=%q\n", i+1, lead.Name, lead.Company, lead.Email)
	}

	return b.String()
}

// normalizeName folds a raw string onto its blocking key: lowercased, only
// letters and digits kept, every other run collapsed to one space. Case and
// punctuation variants ("Acme Corp" vs "Acme Corp.") collide on purpose.
func normalizeName(raw string) string {
	var b strings.Builder
	space := true
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
			continue
		}
		if !space {
			b.WriteRune(' ')
			space = true
		}
	}

	return strings.TrimSpace(b.String())
}

// bigrams returns the set of character-bigram shingles of s.
func bigrams(s string) map[string]bool {
	out := map[string]bool{}
	runes := []rune(s)
	for i := 0; i+1 < len(runes); i++ {
		out[string(runes[i:i+2])] = true
	}

	return out
}

// bigramJaccard scores name similarity in [0,1]: 1 for identical keys, 0 for
// disjoint ones. Two empty keys count as identical (a 1-char name carries no
// bigrams) — the LLM still adjudicates before anything merges.
func bigramJaccard(a, b string) float64 {
	ba, bb := bigrams(a), bigrams(b)
	if len(ba) == 0 && len(bb) == 0 {
		return 1
	}
	if len(ba) == 0 || len(bb) == 0 {
		return 0
	}

	intersection := 0
	for gram := range ba {
		if bb[gram] {
			intersection++
		}
	}
	union := len(ba) + len(bb) - intersection

	return float64(intersection) / float64(union)
}

// clamp01 confines a provider-supplied confidence to [0,1]; a NaN verdict
// counts as zero certainty.
func clamp01(c float64) float64 {
	if math.IsNaN(c) {
		return 0
	}

	return math.Max(0, math.Min(1, c))
}

// redact replaces every occurrence of each secret with a fixed marker. It is
// the single choke point through which anything user-influenced (provider
// messages, store errors) passes before reaching logs, metrics or response
// bodies.
func redact(s string, secrets ...string) string {
	for _, secret := range secrets {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "[redacted]")
		}
	}

	return s
}
