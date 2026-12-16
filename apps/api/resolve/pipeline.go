package resolve

// pipeline.go holds the deterministic stages of issue #8: blocking,
// similarity pre-scoring and the union-find that assembles adjudicated
// pairs into entities. The HTTP handler stays transport-only.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"

	"github.com/webdevshayan/entityflow/apps/api/leads"
)

// similarityThreshold is the pre-score above which a pair goes to the LLM.
const similarityThreshold = 0.8

// entity is one clustered company in the 200 response.
type entity struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	LeadIDs    []string `json:"lead_ids"`
	Confidence float64  `json:"confidence"`
}

// cluster runs the pipeline: blocking by normalized name, pairwise
// similarity pre-scoring, LLM adjudication of the surviving pairs, then
// union into entities. Provider failures abort with the typed error. The
// provider rides in as a parameter (not the handler field) so a per-request
// free-model override can scope the adjudication calls without mutating the
// shared handler state.
func (h *resolveHandler) cluster(ctx context.Context, apiKey string, provider Provider, group []leads.Lead) ([]entity, error) {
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
				verdict, err := provider.Adjudicate(ctx, apiKey, leadRef(group[leftIdx]), leadRef(group[rightIdx]))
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
	return LeadRef{
		Name:    strings.TrimSpace(lead.Name),
		Company: strings.TrimSpace(lead.Company),
		Email:   strings.TrimSpace(lead.Email),
	}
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
