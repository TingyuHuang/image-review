package similarity

import (
	"testing"
	"time"

	"github.com/tingyuhuang/image-review/internal/domain"
)

func TestHamming(t *testing.T) {
	if d := Hamming(0b1010, 0b1000); d != 1 {
		t.Fatalf("want 1, got %d", d)
	}
	if d := Hamming(0xFFFF, 0x0000); d != 16 {
		t.Fatalf("want 16, got %d", d)
	}
}

func TestBKTreeWithin(t *testing.T) {
	tr := NewBKTree()
	tr.Add(0b0000, 1)
	tr.Add(0b0001, 2)
	tr.Add(0b1111, 3)
	got := tr.Within(0b0000, 1)
	// ids 1 and 2 are within distance 1; id 3 is not.
	if len(got) != 2 {
		t.Fatalf("want 2 neighbours, got %v", got)
	}
}

func TestClusterByPHash(t *testing.T) {
	photos := []*domain.Photo{
		{ID: 1, PHash: 0b0000},
		{ID: 2, PHash: 0b0001}, // 1 bit from #1 -> same group
		{ID: 3, PHash: 0xFFFFFFFFFFFFFFFF}, // far away -> alone
	}
	groups := Cluster(photos, 2, 0)
	if groups[1] != groups[2] {
		t.Fatalf("expected 1 and 2 in same group, got %v", groups)
	}
	if _, ok := groups[3]; ok {
		t.Fatalf("expected 3 to be ungrouped, got %v", groups)
	}
	// stable group id = min id in cluster
	if groups[1] != 1 {
		t.Fatalf("expected group id 1, got %d", groups[1])
	}
}

func TestClusterByBurst(t *testing.T) {
	t0 := time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC)
	t1 := t0.Add(1 * time.Second)
	photos := []*domain.Photo{
		{ID: 1, PHash: 0b0000, ShotAt: &t0, CameraModel: "X100"},
		{ID: 2, PHash: 0xFFFFFFFFFFFFFFFF, ShotAt: &t1, CameraModel: "X100"}, // different image, same burst
	}
	groups := Cluster(photos, 2, 3*time.Second)
	if groups[1] != groups[2] {
		t.Fatalf("expected burst grouping to merge 1 and 2, got %v", groups)
	}
}
