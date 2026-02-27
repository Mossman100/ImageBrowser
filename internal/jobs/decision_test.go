package jobs

import (
	"testing"
	"time"
)

func TestNeedsEnqueue(t *testing.T) {
	now := time.Now().UTC()
	older := now.Add(-time.Minute)

	cases := []struct {
		name     string
		existing *time.Time
		state    string
		source   time.Time
		want     bool
	}{
		{name: "new-job", existing: nil, state: "", source: now, want: true},
		{name: "failed-retry", existing: &now, state: "failed", source: now, want: true},
		{name: "mtime-changed", existing: &older, state: "succeeded", source: now, want: true},
		{name: "up-to-date", existing: &now, state: "succeeded", source: now, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := NeedsEnqueue(tc.existing, tc.state, tc.source)
			if got != tc.want {
				t.Fatalf("expected %v, got %v", tc.want, got)
			}
		})
	}
}
