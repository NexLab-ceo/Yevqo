package control

import "testing"

func TestSelfServiceFreePlan(t *testing.T) {
	tests := []struct {
		name string
		code string
		price int64
		want bool
	}{
		{name: "free Pro", code: "pro", price: 0, want: true},
		{name: "paid Pro", code: "pro", price: 599, want: false},
		{name: "free Advanced is not self-service", code: "advanced", price: 0, want: false},
		{name: "Free tier is not an upgrade", code: "free", price: 0, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := selfServiceFreePlan(tt.code, tt.price); got != tt.want {
				t.Fatalf("selfServiceFreePlan(%q, %d) = %v, want %v", tt.code, tt.price, got, tt.want)
			}
		})
	}
}
