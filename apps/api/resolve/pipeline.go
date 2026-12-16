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
	"sync"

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
// cluster runs the pipeline: blocking by normalized name, pairwise
// similarity pre-scoring, LLM adjudication of the surviving pairs under
// the cost knobs in budget.go (per-block top-K, per-request budget,
// bounded concurrency, issue #39 fold-in), then union into entities.
// Provider failures abort with the typed error; an over-budget request
// fails closed before the first paid call. The provider rides in as a
// parameter (not the handler field) so a per-request free-model override
// can scope the adjudication calls without mutating the shared handler
// state.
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

	// Candidate pairs per block: similarity pre-scoring first, then the
	// per-block top-K cap keeps a hot block from fanning out unbounded
	// paid adjudications (issue #39 fold-in). Scores sort descending with
	// a stable tie-break on lead order, so equal scores keep the lowest
	// index pairs first and the selection stays deterministic.
	type candidate struct {
		a, b  int
		score float64
	}
	var candidates []candidate
	for _, indexes := range blocks {
		var blockPairs []candidate
		for a := 0; a < len(indexes); a++ {
			for b := a + 1; b < len(indexes); b++ {
				leftIdx, rightIdx := indexes[a], indexes[b]
				score := similarity(blockKey(group[leftIdx].Name), blockKey(group[rightIdx].Name))
				if score < similarityThreshold {
					continue
				}
				blockPairs = append(blockPairs, candidate{a: leftIdx, b: rightIdx, score: score})
			}
		}
		sort.SliceStable(blockPairs, func(i, j int) bool { return blockPairs[i].score > blockPairs[j].score })
		if len(blockPairs) > MaxPairsPerBlock {
			blockPairs = blockPairs[:MaxPairsPerBlock]
		}
		candidates = append(candidates, blockPairs...)
	}

	// The per-request budget is the backstop across blocks: over-budget
	// requests fail closed BEFORE the first paid provider call — never a
	// partial cluster that silently looks complete (issue #39 fold-in).
	if len(candidates) > MaxAdjudicationsPerRequest {
		return nil, &OverBudgetError{Limit: MaxAdjudicationsPerRequest, Candidates: len(candidates)}
	}

	// Bounded concurrency: a fixed-size worker pool drives the provider
	// calls; each verdict lands in its own slot, so the union pass below
	// stays sequential, race-free and order-independent. A worker that
	// hits an error cancels the shared context so queued jobs drain
	// without spending, while in-flight calls are allowed to finish.
	verdicts := make([]Verdict, len(candidates))
	callErrs := make([]error, len(candidates))
	workers := MaxConcurrentAdjudications
	if workers > len(candidates) {
		workers = len(candidates)
	}
	if workers < 1 {
		workers = 1
	}
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				if callCtx.Err() != nil {
					continue // drain the queue without spending
				}
				verdict, err := provider.Adjudicate(callCtx, apiKey, leadRef(group[candidates[i].a]), leadRef(group[candidates[i].b]))
				if err != nil {
					callErrs[i] = err
					cancel()
					continue
				}
				verdicts[i] = verdict
			}
		}()
	}
	for i := range candidates {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	for _, err := range callErrs {
		if err != nil {
			return nil, err
		}
	}

	for i, cand := range candidates {
		if !verdicts[i].Duplicate {
			continue
		}
		root := union(parent, cand.a, cand.b)
		if mergeConfidence[root] == 0 || verdicts[i].Confidence < mergeConfidence[root] {
			mergeConfidence[root] = verdicts[i].Confidence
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
