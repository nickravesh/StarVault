package vault

import (
	"strconv"

	"starvault/core/domain"
)

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// githubIDs lists the GitHub ids of a page of repos, in order.
func githubIDs(repos []domain.UpstreamRepo) []int64 {
	out := make([]int64, 0, len(repos))
	for _, r := range repos {
		out = append(out, r.ID)
	}
	return out
}
