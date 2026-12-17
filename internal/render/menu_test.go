package render

import "testing"

func TestMenuConfirmHitTest(t *testing.T) {
	tests := []struct {
		name string
		x, y float32
		want MenuConfirmButton
	}{
		{"yes center", 400, 280, MenuConfirmButtonYes},
		{"yes corner", 365, 250, MenuConfirmButtonYes},
		{"no center", 500, 280, MenuConfirmButtonNo},
		{"no corner", 555, 310, MenuConfirmButtonNo},
		{"above", 400, 240, MenuConfirmButtonNone},
		{"between", 455, 280, MenuConfirmButtonNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MenuConfirmHitTest(tt.x, tt.y); got != tt.want {
				t.Fatalf("MenuConfirmHitTest(%v, %v) = %v, want %v", tt.x, tt.y, got, tt.want)
			}
		})
	}
}
