package upload

import (
	"slices"
	"sort"
)

// Coverage tracks acknowledged half-open upload ranges, independently of order.
// Both the gateway and the staging owner verify coverage before publication.
type Coverage struct{ ranges [][2]int64 }

// Add records a successfully written range. Adjacent ranges coalesce.
func (c *Coverage) Add(start, end int64) error {
	if start >= end {
		return nil
	}

	i := sort.Search(len(c.ranges), func(i int) bool { return c.ranges[i][1] >= start })

	j := i
	for j < len(c.ranges) && c.ranges[j][0] <= end {
		start = min(start, c.ranges[j][0])
		end = max(end, c.ranges[j][1])
		j++
	}

	if i == j && len(c.ranges) >= 100000 {
		return ErrTooManyRanges
	}

	c.ranges = slices.Replace(c.ranges, i, j, [2]int64{start, end})

	return nil
}

// Complete reports whether every byte up to the observed size was written.
func (c *Coverage) Complete(size int64) bool {
	return size == 0 && len(c.ranges) == 0 || len(c.ranges) == 1 && c.ranges[0] == [2]int64{0, size}
}
