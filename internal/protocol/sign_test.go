package protocol

import "testing"

func TestSignMatchesCapturedSamples(t *testing.T) {
	samples := []struct {
		params map[string]any
		want   string
	}{
		{map[string]any{"s": 2, "stamp": int64(1797593432120)}, "a6a98a23a92bce1edc8e59c3d939ca19"},
		{map[string]any{"s": 2, "stamp": int64(1797593436962)}, "f025f3b347568291e77e5f4e13efbe55"},
		{map[string]any{"s": 2, "stamp": int64(1797593432121)}, "450eb9edbc669366dfd8b0c36b73348d"},
		{map[string]any{"s": 2, "stamp": int64(1797593437446)}, "03b88e0212299c6ddf289b393fcc38da"},
		{map[string]any{"materialType": 1, "s": 2, "stamp": int64(1797593432674)}, "fa1a7f2b636fd5b91fbe28a9e380cdea"},
		{map[string]any{"materialType": 2, "s": 2, "stamp": int64(1797593437282)}, "3f811a13e059b6b8c2e13993a4aa7f38"},
		{map[string]any{"materialType": 3, "s": 2, "stamp": int64(1797593437283)}, "5e514463d272ee8d7fd40186daec586e"},
	}

	for i, s := range samples {
		got, qs := Sign(s.params)
		if got != s.want {
			t.Errorf("sample %d (%s): got %s, want %s", i, qs, got, s.want)
		}
	}
}
