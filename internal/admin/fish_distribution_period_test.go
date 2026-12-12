package admin

import (
	"net/http/httptest"
	"strings"
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/logging"
)

func TestFishDistributionPeriodValidation(t *testing.T) {
	db := testDB(t)
	s := NewServer(config.Admin{}, db, logging.Discard(), WebFS())
	const key = "fish_distribution_period_real_hours"
	post := func(value string, want int) {
		t.Helper()
		body := `{"key":"` + key + `","value":"` + value + `"}`
		r := httptest.NewRequest("POST", "/api/tunables", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.handleTunableSet(w, r)
		if w.Code != want {
			t.Fatalf("value %q: status=%d, want %d", value, w.Code, want)
		}
	}
	for _, value := range []string{"0.5", "168", "1.25"} {
		post(value, 200)
		assertQueueContains(t, db, "reload_tunables")
	}
	for _, value := range []string{"0.49", "168.1", "NaN", "+Inf", "1abc", ""} {
		post(value, 400)
	}
	if got, ok, err := db.TunableGet(t.Context(), key); err != nil || !ok || got != "1.25" {
		t.Fatalf("last valid period: got=%q ok=%v err=%v", got, ok, err)
	}
}
