package traffic

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"
)

type Config struct {
	URL       string
	Host      string
	Every     time.Duration
	BookEvery int
	Waiting   int
	Timeout   time.Duration
	Summary   time.Duration
}

type Traffic struct {
	config Config
	client *http.Client
	log    *slog.Logger
	tally  tally
	people registry
}

func New(config Config, log *slog.Logger) (*Traffic, error) {
	address, err := url.Parse(config.URL)
	if err != nil || address.Scheme != "http" || address.Host == "" {
		return nil, errors.New("the url must be like http://address")
	}
	if config.Every <= 0 || config.BookEvery <= 0 || config.Waiting <= 0 || config.Timeout <= 0 || config.Summary <= 0 {
		return nil, errors.New("times and quantities must be greater than zero")
	}
	return &Traffic{config: config, client: &http.Client{Timeout: config.Timeout}, log: log}, nil
}

func (t *Traffic) Run(ctx context.Context) {
	next := time.NewTicker(t.config.Every)
	defer next.Stop()
	summary := time.NewTicker(t.config.Summary)
	defer summary.Stop()

	var visits sync.WaitGroup
	waiting := make(chan struct{}, t.config.Waiting)
	untilTheEnd := context.WithoutCancel(ctx)

	for number := 0; ; {
		select {
		case <-ctx.Done():
			visits.Wait()
			t.logSummary()
			return
		case <-summary.C:
			t.logSummary()
		case <-next.C:
			select {
			case waiting <- struct{}{}:
				visit := number
				number++
				visits.Go(func() {
					defer func() { <-waiting }()
					t.visit(untilTheEnd, visit)
				})
			default:
				t.tally.add("skipped")
			}
		}
	}
}

func (t *Traffic) visit(ctx context.Context, number int) {
	if number%t.config.BookEvery == 0 {
		t.bookAndCancel(ctx)
		return
	}
	switch number % 4 {
	case 0:
		t.consultAvailability(ctx)
	case 1:
		t.get(ctx, "/professionals", nil)
	case 2:
		t.get(ctx, "/appointments?status=scheduled", nil)
	case 3:
		t.get(ctx, "/clients", nil)
	}
}

func (t *Traffic) logSummary() {
	counts := t.tally.take()
	t.log.Info("requests", "answered", counts["2xx"], "refused", counts["4xx"],
		"errors", counts["5xx"], "unanswered", counts["unanswered"], "skipped", counts["skipped"])
}

type tally struct {
	mutex  sync.Mutex
	counts map[string]int
}

func (t *tally) add(kind string) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if t.counts == nil {
		t.counts = map[string]int{}
	}
	t.counts[kind]++
}

func (t *tally) take() map[string]int {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	counts := t.counts
	t.counts = nil
	return counts
}
