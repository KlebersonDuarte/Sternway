package evidence

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KlebersonDuarte/Sternway/internal/verdict"
)

var windowInQuery = regexp.MustCompile(`\[(\d+)s\]`)

// traffic answers like Prometheus for an application that receives one request in each interval.
type traffic struct {
	every time.Duration
	fails func(after time.Duration, number int) bool
	now   time.Duration
}

func (s *traffic) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	query := r.PostFormValue("query")
	value := 1.0
	if found := windowInQuery.FindStringSubmatch(query); found != nil {
		length, _ := strconv.Atoi(found[1])
		total, failed := 0.0, 0.0
		for number := 0; time.Duration(number)*s.every <= s.now; number++ {
			after := time.Duration(number) * s.every
			if after <= s.now-time.Duration(length)*time.Second {
				continue
			}
			total++
			if s.fails(after, number) {
				failed++
			}
		}
		switch {
		case strings.HasPrefix(query, "histogram"):
			value = 0.04
		case strings.HasPrefix(query, "100 *"):
			value = 100 * failed / total
		default:
			value = total
		}
	}
	fmt.Fprintf(w, `{"status":"success","data":{"result":[{"value":[1,"%f"]}]}}`, value)
}

func judge(t *testing.T, server *traffic, limits verdict.Limits) (verdict.Decision, time.Duration) {
	t.Helper()
	listener := httptest.NewServer(server)
	defer listener.Close()
	prometheus := connect(t, listener.URL)
	state := verdict.Start(started)
	for server.now = 0; server.now <= time.Hour; server.now += 15 * time.Second {
		at := started.Add(server.now)
		sinceStart, sinceLast := state.Windows(at)
		evidence, err := prometheus.Read(context.Background(), Question{
			Names: names, Version: asked.Version, SinceStart: sinceStart, SinceLast: sinceLast,
			SinceWarm: state.SinceWarm(at, limits.WarmUp), Enough: limits.MinimumRequests,
		})
		if err != nil {
			t.Fatal(err)
		}
		var decision verdict.Decision
		state, decision = verdict.Decide(state, verdict.Reading{
			At: at, Copies: verdict.Copies{Ready: true}, Dependency: verdict.Dependency{Available: true}, Evidence: evidence,
		}, limits)
		if decision.Verdict != verdict.Observing {
			return decision, server.now
		}
	}
	t.Fatal("there was no verdict in one hour")
	return verdict.Decision{}, 0
}

func TestReadingsWithFewRequests(t *testing.T) {
	burst := func(length time.Duration) func(time.Duration, int) bool {
		return func(after time.Duration, _ int) bool { return after >= 50*time.Second && after < 50*time.Second+length }
	}
	oneInThree := func(_ time.Duration, number int) bool { return number%3 == 0 }
	from := func(moment time.Duration) func(time.Duration, int) bool {
		return func(after time.Duration, _ int) bool { return after >= moment }
	}
	tests := map[string]struct {
		fails   func(time.Duration, int) bool
		every   []time.Duration
		observe time.Duration
		minimum float64
		want    verdict.Verdict
	}{
		"three errors together are one bad reading": {burst(3 * time.Second), eachOf(1, 1.5, 2, 3), 2 * time.Minute, 50, verdict.Passed},
		"no errors":          {burst(0), eachOf(0.2, 1, 3), 2 * time.Minute, 50, verdict.Passed},
		"one error in three": {oneInThree, eachOf(0.2, 1, 1.5, 2, 3), 2 * time.Minute, 50, verdict.Rejected},
		"everything fails with very few requests": {from(0), eachOf(5, 20), 2 * time.Minute, 5, verdict.Rejected},
		"stops working near the end":              {from(1728 * time.Second), eachOf(0.2, 1, 2), 30 * time.Minute, 50, verdict.Rejected},
	}
	for name, test := range tests {
		for _, every := range test.every {
			t.Run(fmt.Sprintf("%s, each %s", name, every), func(t *testing.T) {
				decision, after := judge(t, &traffic{every: every, fails: test.fails}, verdict.Limits{
					ErrorPercent: 5, Slow: 500 * time.Millisecond, MinimumRequests: test.minimum, ObserveFor: test.observe,
					ReadyWithin: 3 * time.Minute, EvidenceWithin: max(5*time.Minute, test.observe), WarmUp: 30 * time.Second,
				})
				if decision.Verdict != test.want {
					t.Fatalf("got %s %s after %s: %s", decision.Verdict, decision.Reason, after, decision.Message)
				}
				t.Logf("%s %s after %s", decision.Verdict, decision.Reason, after)
			})
		}
	}
}

func eachOf(values ...float64) []time.Duration {
	var all []time.Duration
	for _, value := range values {
		all = append(all, time.Duration(value*float64(time.Second)))
	}
	return all
}
