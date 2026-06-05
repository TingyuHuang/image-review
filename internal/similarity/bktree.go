// Package similarity groups visually similar photos using perceptual-hash
// distance and burst (shot-time) proximity.
package similarity

import "math/bits"

// Hamming returns the number of differing bits between two 64-bit pHashes.
func Hamming(a, b uint64) int { return bits.OnesCount64(a ^ b) }

// bkNode is a node in the BK-tree keyed by pHash.
type bkNode struct {
	hash     uint64
	ids      []int64        // photo ids sharing this exact hash
	children map[int]*bkNode // edge = Hamming distance to child
}

// BKTree indexes pHashes for efficient bounded-distance neighbour queries.
type BKTree struct {
	root *bkNode
}

// NewBKTree returns an empty tree.
func NewBKTree() *BKTree { return &BKTree{} }

// Add inserts a photo id under its pHash.
func (t *BKTree) Add(hash uint64, id int64) {
	if t.root == nil {
		t.root = &bkNode{hash: hash, ids: []int64{id}, children: map[int]*bkNode{}}
		return
	}
	cur := t.root
	for {
		d := Hamming(hash, cur.hash)
		if d == 0 {
			cur.ids = append(cur.ids, id)
			return
		}
		child, ok := cur.children[d]
		if !ok {
			cur.children[d] = &bkNode{hash: hash, ids: []int64{id}, children: map[int]*bkNode{}}
			return
		}
		cur = child
	}
}

// Within returns the ids of all photos whose pHash is within maxDist of hash.
func (t *BKTree) Within(hash uint64, maxDist int) []int64 {
	if t.root == nil {
		return nil
	}
	var out []int64
	stack := []*bkNode{t.root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		d := Hamming(hash, n.hash)
		if d <= maxDist {
			out = append(out, n.ids...)
		}
		lo, hi := d-maxDist, d+maxDist
		for edge, child := range n.children {
			if edge >= lo && edge <= hi {
				stack = append(stack, child)
			}
		}
	}
	return out
}
