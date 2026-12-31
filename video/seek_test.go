package video

import (
	"testing"
	"time"
)

func TestClampSeekPosition(t *testing.T) {
	duration := 10 * time.Second
	tests := []struct {
		name string
		pos  time.Duration
		dur  time.Duration
		want time.Duration
	}{
		{name: "negative", pos: -time.Second, dur: duration, want: 0},
		{name: "inside", pos: 5 * time.Second, dur: duration, want: 5 * time.Second},
		{name: "exact end", pos: duration, dur: duration, want: duration - seekEndMargin},
		{name: "past end", pos: 15 * time.Second, dur: duration, want: duration - seekEndMargin},
		{name: "short stream", pos: 50 * time.Millisecond, dur: 40 * time.Millisecond, want: 0},
		{name: "unknown duration", pos: 5 * time.Second, dur: 0, want: 5 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := clampSeekPosition(tt.pos, tt.dur); got != tt.want {
				t.Fatalf("clampSeekPosition(%v, %v) = %v, want %v", tt.pos, tt.dur, got, tt.want)
			}
		})
	}
}
