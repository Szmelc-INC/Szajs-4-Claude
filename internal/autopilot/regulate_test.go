package autopilot

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Szmelc-INC/Agentic-101/internal/budget/plan"
)

func TestRegulateStep(t *testing.T) {
	c := DefaultConfig()
	prev := RegSample{At: 10000, U5: 0.30, U7: 0.5, H7: 20, M5: 200}
	base := RegState{Level: 1, Window: window(prev), Last: prev}
	at := func(u5, h7 float64, m5 int) RegSample { // 30 min after prev
		return RegSample{At: prev.At + 1800, U5: u5, U7: 0.5, H7: h7, M5: m5}
	}
	cases := []struct {
		name    string
		st      RegState
		s       RegSample
		running int
		want    int
	}{
		{"under target → up", base, at(0.32, 20, 170), 1, 2},
		{"in band holds", base, at(0.32, 100, 170), 1, 1},
		{"over target → down", RegState{Level: 3, Window: base.Window, Last: prev}, at(0.40, 100, 170), 2, 2},
		{"hold limit ahead → down two", RegState{Level: 3, Window: base.Window, Last: prev}, at(0.50, 20, 170), 2, 1},
		{"starved pool does not climb", RegState{Level: 2, Window: base.Window, Last: prev}, at(0.32, 20, 170), 0, 2},
		{"past spawn stop holds", RegState{Level: 3, Window: base.Window, Last: prev}, at(0.90, 20, 170), 2, 3},
		{"frozen after reversals", RegState{Level: 1, Window: base.Window, Last: prev, Reversals: 3}, at(0.32, 20, 170), 1, 1},
		{"too soon holds", base, RegSample{At: prev.At + 300, U5: 0.31, U7: 0.5, H7: 20, M5: 195}, 1, 1},
		{"5h reset → default level", RegState{Level: 4, Window: base.Window, Last: prev}, at(0.05, 20, 290), 3, 1},
		{"usage drop, same reset → keeps level", RegState{Level: 3, Window: base.Window, Last: prev}, at(0.20, 20, 170), 2, 3},
		{"top of the ladder holds", RegState{Level: len(Ladder) - 1, Window: base.Window, Last: prev}, at(0.32, 20, 170), 4, len(Ladder) - 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, d := c.regulateStep(tc.st, tc.s, tc.running, 0.1)
			if d.To != tc.want {
				t.Fatalf("level %d, want %d (%s)", d.To, tc.want, d)
			}
		})
	}
}

func TestRegulateCountsReversals(t *testing.T) {
	c := DefaultConfig()
	prev := RegSample{At: 10000, U5: 0.30, U7: 0.5, H7: 100, M5: 200}
	st := RegState{Level: 2, Window: window(prev), Last: prev, LastDir: 1}
	st, d := c.regulateStep(st, RegSample{At: 11800, U5: 0.40, U7: 0.5, H7: 100, M5: 170}, 1, 0.1)
	if d.To != 1 || st.Reversals != 1 || st.LastDir != -1 {
		t.Fatalf("got %+v / %s", st, d)
	}
}

func TestRegulateWritesCapAndMode(t *testing.T) {
	e, _ := engine(t, plan.Result{Tier: "MAX", Agents: 5, U5: 0.32, U7: 0.5, H7: 20, M5: 170, Src: "live"})
	e.Cfg.Limits.RegulateEveryS = 1800
	prev := RegSample{At: e.St.Now().Unix() - 1800, U5: 0.30, U7: 0.5, H7: 20, M5: 200}
	b, _ := json.Marshal(RegState{Level: 1, Window: window(prev), Last: prev})
	if err := e.St.Put("regulate.json", string(b)); err != nil {
		t.Fatal(err)
	}
	p, _ := e.Budget.Plan(context.Background(), true)
	d, ok := e.Regulate(context.Background(), p, 1, true)
	if !ok || d.To != 2 {
		t.Fatalf("decision %v %s", ok, d)
	}
	if e.MaxWorkers() != 1 || e.Mode() != "HIGH" {
		t.Fatalf("cap %d mode %s, want 1 HIGH", e.MaxWorkers(), e.Mode())
	}
	if _, ok := e.Regulate(context.Background(), p, 1, false); ok {
		t.Fatal("ran again inside its cadence")
	}
}

func TestReviewSpawnsOncePerDay(t *testing.T) {
	e, u := engine(t, plan.Result{Tier: "MAX", Agents: 5, U5: 0.2, U7: 0.5, H7: 50, M5: 200, Src: "live"})
	e.Cfg.Limits.ReviewEveryS = 86400
	_ = e.St.Put("rank.for", e.St.Now().Unix()+200*60)
	for range 2 {
		if err := e.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	for _, j := range u.jobs {
		if j.ID == RoleReview {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("review spawned %d times, want 1 (jobs %v)", n, u.jobs)
	}
}

// logSample is a budget reading at a local time of 2026-12-26 with the reset that applied then.
func logSample(t *testing.T, at, reset string, u5, u7 float64) RegSample {
	t.Helper()
	p := func(s string) time.Time {
		v, err := time.Parse(time.DateTime, "2026-12-26 "+s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	a, r := p(at), p(reset)
	return RegSample{At: a.Unix(), U5: u5, U7: u7, H7: 15, M5: int(r.Sub(a).Minutes())}
}

// The regulate lines of autopilot.log, 2026-12-26 (T-0255): window 11:50-16:50, then 16:50-21:50.
func TestRegulateReplaysLog(t *testing.T) {
	c := DefaultConfig()
	var st RegState
	for _, l := range []struct {
		at, reset string
		u5        float64
		running   int
		why       string
	}{
		{"12:57:02", "16:50:00", 0.92, 1, "first sample"}, // logged as "new 5h window"
		{"12:57:05", "16:50:00", 0.92, 1, "too soon"},
		{"13:28:05", "16:50:00", 0.95, 0, "past the spawn stop"},
		{"16:02:03", "16:50:00", 0.98, 0, "past the spawn stop"},
		{"16:33:06", "16:50:00", 0.98, 0, "past the spawn stop"},
		{"17:04:02", "21:50:00", 0.25, 1, "new 5h window"},
	} {
		var d RegDecision
		st, d = c.regulateStep(st, logSample(t, l.at, l.reset, l.u5, 0.67), l.running, 0.1)
		if d.To != 1 || !strings.HasPrefix(d.Why, l.why) {
			t.Errorf("%s: %s, want L1 %q", l.at, d, l.why)
		}
	}
}

func TestFit(t *testing.T) {
	c := DefaultConfig()
	for _, tc := range []struct {
		base      float64
		effort    string
		escalated bool
		want      string // "" = wait
	}{
		{0.50, "high", false, "high"},
		{0.84, "high", false, "high"},
		{0.87, "high", false, "medium"}, // T-0204, 12:50:34
		{0.87, "high", true, ""},
		{0.84, "xhigh", true, ""},
		{0.94, "medium", true, "medium"},
		{0.94, "low", false, "low"},
	} {
		_, eff, ok := c.fit(tc.base, "HIGH", tc.effort, tc.escalated)
		if !ok {
			eff = ""
		}
		if eff != tc.want {
			t.Errorf("fit(%v %s escalated=%v) = %q, want %q", tc.base, tc.effort, tc.escalated, eff, tc.want)
		}
	}
}
