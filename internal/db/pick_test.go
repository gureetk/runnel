// SPDX-License-Identifier: GPL-3.0-or-later

package db

import (
	"context"
	"strings"
	"testing"
)

// TestHomePickQueryPlan checks that the candidate query for HomePick drives
// from libraries into items_list (library_id, type) and items_series, and
// checks backdrops via images_item, never scanning items, files or images.
func TestHomePickQueryPlan(t *testing.T) {
	d, _ := openTemp(t)
	ctx := context.Background()

	for _, tc := range []struct {
		name string
		acc  Access
	}{
		{"all libraries", AllAccess()},
		{"one library", OnlyLibraries([]int64{1})},
		{"two libraries", OnlyLibraries([]int64{1, 2})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := d.r.QueryContext(ctx, "EXPLAIN QUERY PLAN "+homePickCandidatesQuery(tc.acc))
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var lines []string
			for rows.Next() {
				var id, parent, notused int
				var detail string
				if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
					t.Fatal(err)
				}
				lines = append(lines, detail)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			plan := strings.Join(lines, "\n")
			t.Logf("plan (%s):\n%s", tc.name, plan)
			for _, bad := range []string{"SCAN items", "SCAN i", "SCAN e", "SCAN files", "SCAN f", "SCAN images", "SCAN im", "SCAN item_files"} {
				if strings.Contains(plan, bad) {
					t.Errorf("unexpected table scan %q in plan:\n%s", bad, plan)
				}
			}
			if !strings.Contains(plan, "items_added") && !strings.Contains(plan, "items_list") {
				t.Errorf("expected (library_id, type) index (items_added or items_list) in plan:\n%s", plan)
			}
			for _, want := range []string{"items_series", "images_item"} {
				if !strings.Contains(plan, want) {
					t.Errorf("expected index %q in plan:\n%s", want, plan)
				}
			}
		})
	}
}
