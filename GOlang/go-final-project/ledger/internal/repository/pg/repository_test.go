package pg

import "testing"

// TestWholeRubles проверяет точный разбор сумм без округления дробной части.
func TestWholeRubles(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  int
		ok    bool
	}{
		{"450.00", 450, true},
		{"0.00", 0, true},
		{"4.50", 0, false},
		{"999999999999999999999.00", 0, false},
	} {
		t.Run(tc.value, func(t *testing.T) {
			got, err := wholeRubles(tc.value)
			if (err == nil) != tc.ok || got != tc.want {
				t.Fatalf("wholeRubles(%q) = %d, %v; want %d, valid=%v", tc.value, got, err, tc.want, tc.ok)
			}
		})
	}
}
