package index

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
)

func TestNeighborsDirectionPagingAndEmpty(t *testing.T) {
	s, root := fixture(t)
	ctx := context.Background()
	write(t, root, "A.md", "# A\n\n[[B]] [[C]] [[#A]] [[B]] [[missing]]")
	write(t, root, "B.md", "# Beta\n\n[[A]] [[A]]")
	write(t, root, "C.md", "# Gamma")
	write(t, root, "D.md", "# Delta\n\n[[A]] [[B]]")
	write(t, root, "Empty.md", "# Empty\n\n[[#Empty]]")
	syncNow(t, s, root)
	want := []Neighbor{{"B.md", "Beta", "both"}, {"C.md", "Gamma", "out"}, {"D.md", "Delta", "in"}}
	for _, tc := range []struct {
		path                 string
		offset, limit, total int
		items                []Neighbor
	}{
		{"A.md", 0, 2, 3, want[:2]},
		{"A.md", 2, 2, 3, want[2:]},
		{"A.md", 3, 2, 3, nil},
		{"A.md", 2000, 2, 3, nil},
		{"B.md", 0, 2, 2, []Neighbor{{"A.md", "A", "both"}, {"D.md", "Delta", "in"}}},
		{"Empty.md", 0, 2, 0, nil},
	} {
		got, err := s.Neighbors(ctx, tc.path, tc.offset, tc.limit, EdgeFilter{})
		if err != nil || got.Total != tc.total || got.Offset != tc.offset || got.Limit != tc.limit || got.Items == nil || !slices.Equal(got.Items, tc.items) {
			t.Fatalf("%+v: %#v %v", tc, got, err)
		}
	}
	p, err := s.Neighbors(ctx, "A.md", -1, 0, EdgeFilter{})
	if err != nil || p.Limit != 50 || p.Offset != 0 || !slices.Equal(p.Items, want) {
		t.Fatal(p, err)
	}
	if p, err = s.Neighbors(ctx, "C.md", 0, 2000, EdgeFilter{}); err != nil || p.Limit != 200 || len(p.Items) != 1 || p.Items[0].Direction != "in" {
		t.Fatal(p, err)
	}
	if _, err = s.Neighbors(ctx, "absent.md", 0, 3, EdgeFilter{}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
}
