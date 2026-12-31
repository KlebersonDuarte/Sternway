package traffic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeAPI struct {
	mutex         sync.Mutex
	professionals int
	clients       int
	booked        map[string]bool
	cancelled     int
	twice         int
	noSlots       bool
	requests      atomic.Int64
	hosts         sync.Map
	broken        atomic.Bool
}

func (a *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.requests.Add(1)
	a.hosts.Store(r.Host, true)
	if a.broken.Load() {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	a.mutex.Lock()
	defer a.mutex.Unlock()

	reply := func(status int, body any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	people := func(quantity int, name, email string) map[string]any {
		items := []map[string]any{{"id": 99, "name": name + " Junior", "email": "x" + email}}
		if quantity > 0 {
			items = append(items, map[string]any{"id": quantity, "name": name, "email": email})
		}
		return map[string]any{"items": items}
	}

	switch path := r.Method + " " + r.URL.Path; {
	case path == "GET /professionals":
		reply(200, people(a.professionals, professionalName, ""))
	case path == "POST /professionals":
		a.professionals++
		reply(201, map[string]any{"id": a.professionals})
	case path == "GET /clients":
		reply(200, people(a.clients, clientName, clientEmail))
	case path == "POST /clients":
		a.clients++
		reply(201, map[string]any{"id": a.clients})
	case strings.HasSuffix(path, "/availability"):
		if a.professionals == 0 {
			reply(404, nil)
			return
		}
		slots := []map[string]any{{"start": "09:00:00"}}
		if a.noSlots {
			slots = nil
		}
		reply(200, map[string]any{"slots": slots})
	case path == "POST /appointments":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		start := fmt.Sprint(body["start"])
		if a.booked[start] {
			a.twice++
			reply(409, nil)
			return
		}
		a.booked[start] = true
		reply(201, map[string]any{"id": len(a.booked)})
	case strings.HasSuffix(path, "/cancel"):
		a.cancelled++
		reply(200, nil)
	default:
		reply(200, nil)
	}
}

func newTraffic(t *testing.T, handler http.Handler, change func(*Config)) (*Traffic, *bytes.Buffer) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	config := Config{
		URL: server.URL, Host: "shop.localhost", Every: time.Millisecond, BookEvery: 5,
		Waiting: 10, Timeout: time.Second, Summary: time.Hour,
	}
	if change != nil {
		change(&config)
	}
	var log bytes.Buffer
	visitors, err := New(config, slog.New(slog.NewTextHandler(&log, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return visitors, &log
}

func runFor(visitors *Traffic, duration time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), duration)
	defer cancel()
	visitors.Run(ctx)
}

func TestBooksRepeatsTheSameTimeAndCancels(t *testing.T) {
	api := &fakeAPI{booked: map[string]bool{}}
	visitors, _ := newTraffic(t, api, nil)

	visitors.bookAndCancel(t.Context())

	if len(api.booked) != 1 || api.twice != 1 || api.cancelled != 1 {
		t.Fatalf("booked %d, repeated %d, cancelled %d", len(api.booked), api.twice, api.cancelled)
	}
}

func TestUsesTheSamePeopleAfterARestart(t *testing.T) {
	api := &fakeAPI{booked: map[string]bool{}}
	for range 3 {
		visitors, _ := newTraffic(t, api, nil)
		runFor(visitors, 50*time.Millisecond)
	}
	if api.professionals != 1 || api.clients != 1 {
		t.Fatalf("created %d professionals and %d clients", api.professionals, api.clients)
	}
}

func TestCreatesThePeopleAgainWhenTheDatabaseIsNew(t *testing.T) {
	api := &fakeAPI{booked: map[string]bool{}}
	visitors, _ := newTraffic(t, api, nil)
	visitors.bookAndCancel(t.Context())
	api.professionals, api.clients = 0, 0

	visitors.bookAndCancel(t.Context())
	visitors.bookAndCancel(t.Context())

	if api.professionals != 1 {
		t.Fatalf("created %d professionals", api.professionals)
	}
}

func TestADayWithoutFreeTimesIsNotAnError(t *testing.T) {
	api := &fakeAPI{booked: map[string]bool{}, noSlots: true}
	visitors, _ := newTraffic(t, api, nil)

	visitors.bookAndCancel(t.Context())

	if len(api.booked) != 0 || visitors.tally.take()["4xx"] != 0 {
		t.Fatal("tried to book without a free time")
	}
}

func TestContinuesWhileTheAPIIsBrokenAndAfterItReturns(t *testing.T) {
	api := &fakeAPI{booked: map[string]bool{}}
	api.broken.Store(true)
	visitors, log := newTraffic(t, api, nil)
	time.AfterFunc(100*time.Millisecond, func() { api.broken.Store(false) })

	runFor(visitors, 300*time.Millisecond)

	if api.requests.Load() < 50 || len(api.booked) == 0 {
		t.Fatalf("%d requests and %d bookings", api.requests.Load(), len(api.booked))
	}
	if strings.Contains(log.String(), "errors=0") {
		t.Fatalf("the errors are not in the summary: %s", log)
	}
}

func TestASlowAPIDoesNotAccumulateRequests(t *testing.T) {
	var now, most atomic.Int64
	slow := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		most.Store(max(most.Load(), now.Add(1)))
		defer now.Add(-1)
		time.Sleep(50 * time.Millisecond)
	})
	visitors, log := newTraffic(t, slow, func(c *Config) { c.Waiting = 3 })

	runFor(visitors, 200*time.Millisecond)

	if most.Load() > 3 {
		t.Fatalf("%d requests at the same time", most.Load())
	}
	if strings.Contains(log.String(), "skipped=0") {
		t.Fatalf("the skipped requests are not in the summary: %s", log)
	}
}

func TestAnAPIThatDoesNotAnswerIsCounted(t *testing.T) {
	stuck := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	visitors, _ := newTraffic(t, stuck, func(c *Config) { c.Timeout = 20 * time.Millisecond })

	if status := visitors.get(t.Context(), "/clients", nil); status != 0 {
		t.Fatalf("status %d", status)
	}
	if visitors.tally.take()["unanswered"] != 1 {
		t.Fatal("the request was not counted")
	}
}

func TestFinishesTheBookingBeforeStopping(t *testing.T) {
	api := &fakeAPI{booked: map[string]bool{}}
	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(10 * time.Millisecond)
		api.ServeHTTP(w, r)
	})
	visitors, _ := newTraffic(t, slow, func(c *Config) { c.BookEvery = 1 })

	runFor(visitors, 80*time.Millisecond)

	if len(api.booked) == 0 || len(api.booked) != api.cancelled {
		t.Fatalf("booked %d and cancelled %d", len(api.booked), api.cancelled)
	}
}

func TestAsksForTheApplicationByName(t *testing.T) {
	api := &fakeAPI{booked: map[string]bool{}}
	visitors, _ := newTraffic(t, api, nil)
	visitors.get(t.Context(), "/clients", nil)
	if _, asked := api.hosts.Load("shop.localhost"); !asked {
		t.Fatal("the name of the application was not sent")
	}
}

func TestRefusesWrongSettings(t *testing.T) {
	right := Config{URL: "http://a", Every: 1, BookEvery: 1, Waiting: 1, Timeout: 1, Summary: 1}
	for name, change := range map[string]func(*Config){
		"without address": func(c *Config) { c.URL = "" },
		"without scheme":  func(c *Config) { c.URL = "traefik" },
		"without pause":   func(c *Config) { c.Every = 0 },
		"never books":     func(c *Config) { c.BookEvery = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			config := right
			change(&config)
			if _, err := New(config, slog.Default()); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}
