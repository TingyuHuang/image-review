package similarity

import (
	"time"

	"github.com/tingyuhuang/image-review/internal/domain"
)

// unionFind is a classic disjoint-set over photo indices.
type unionFind struct{ parent []int }

func newUnionFind(n int) *unionFind {
	p := make([]int, n)
	for i := range p {
		p[i] = i
	}
	return &unionFind{parent: p}
}

func (u *unionFind) find(x int) int {
	for u.parent[x] != x {
		u.parent[x] = u.parent[u.parent[x]]
		x = u.parent[x]
	}
	return x
}

func (u *unionFind) union(a, b int) {
	ra, rb := u.find(a), u.find(b)
	if ra != rb {
		u.parent[ra] = rb
	}
}

// Cluster assigns a similar_group_id to each photo. Two photos join the same
// group when their pHash Hamming distance is <= threshold, OR they were shot on
// the same camera within burstWindow of each other. Groups of size 1 get no id.
//
// Returns a map of photoID -> groupID (only for photos that belong to a group
// with more than one member).
func Cluster(photos []*domain.Photo, threshold int, burstWindow time.Duration) map[int64]int64 {
	n := len(photos)
	result := make(map[int64]int64)
	if n == 0 {
		return result
	}

	uf := newUnionFind(n)
	idxByID := make(map[int64]int, n)
	tree := NewBKTree()
	for i, p := range photos {
		idxByID[p.ID] = i
		tree.Add(p.PHash, p.ID)
	}

	// pHash neighbours.
	for i, p := range photos {
		for _, nid := range tree.Within(p.PHash, threshold) {
			if j, ok := idxByID[nid]; ok && j != i {
				uf.union(i, j)
			}
		}
	}

	// Burst proximity: photos are pre-sorted by shot_at (NULLs last) by the caller's query.
	if burstWindow > 0 {
		for i := 1; i < n; i++ {
			a, b := photos[i-1], photos[i]
			if a.ShotAt == nil || b.ShotAt == nil {
				continue
			}
			if a.CameraModel != "" && a.CameraModel == b.CameraModel {
				if b.ShotAt.Sub(*a.ShotAt) <= burstWindow {
					uf.union(i-1, i)
				}
			}
		}
	}

	// Count membership per root; only roots with >1 member become real groups.
	rootMembers := make(map[int][]int)
	for i := range photos {
		r := uf.find(i)
		rootMembers[r] = append(rootMembers[r], i)
	}
	for root, members := range rootMembers {
		if len(members) < 2 {
			continue
		}
		// Stable group id: the smallest photo id in the cluster.
		groupID := photos[root].ID
		for _, m := range members {
			if photos[m].ID < groupID {
				groupID = photos[m].ID
			}
		}
		for _, m := range members {
			result[photos[m].ID] = groupID
		}
	}
	return result
}
