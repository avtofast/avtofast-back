package usecase

import (
	"testing"
	"time"
)

func TestNextStreakCountsTashkentDays(t *testing.T) {
	day := func(s string) *string { return &s }
	// 20:30 UTC on the 1st is already 01:30 on the 2nd in Tashkent.
	lateEvening := time.Date(2026, 12, 1, 20, 30, 0, 0, time.UTC)

	cases := []struct {
		name string
		last *string
		now  time.Time
		in   int
		want int
	}{
		{"first activity", nil, lateEvening, 0, 1},
		{"same Tashkent day", day("2026-12-02"), lateEvening, 4, 4},
		{"yesterday in Tashkent", day("2026-12-01"), lateEvening, 4, 5},
		{"missed a day", day("2026-11-30"), lateEvening, 4, 1},
		{"UTC morning, same local day", day("2026-12-01"), time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC), 2, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := nextStreak(tc.in, tc.last, tc.now); got != tc.want {
				t.Fatalf("nextStreak = %d, want %d", got, tc.want)
			}
		})
	}
}
