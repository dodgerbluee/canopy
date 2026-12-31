package garden

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestSkyOf(t *testing.T) {
	n := func(v int16) pgtype.Int2 { return pgtype.Int2{Int16: v, Valid: true} }
	none := pgtype.Int2{}
	dry, wet, trace := 0.0, 1.3, 0.2
	for _, c := range []struct {
		rain        *float64
		cloud, code pgtype.Int2
		want        string
	}{
		{&dry, n(15), n(3), "CLEAR"}, // one overcast hour is not an overcast day
		{&dry, n(50), n(3), "PARTLY_CLOUDY"},
		{&dry, n(97), n(3), "CLOUDY"},
		{&trace, n(20), n(51), "CLEAR"},
		{&wet, n(20), n(61), "RAIN"},
		{&wet, n(90), n(95), "STORM"},
		{&wet, n(90), n(73), "SNOW"},
		{&wet, none, none, "RAIN"},
		{&dry, none, none, ""},
		{nil, none, none, ""},
	} {
		if got := skyOf(c.rain, c.cloud, c.code); got != c.want {
			t.Errorf("skyOf(%v, %v, %v) = %q, want %q", c.rain, c.cloud, c.code, got, c.want)
		}
	}
}
