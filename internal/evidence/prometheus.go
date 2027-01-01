package evidence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/KlebersonDuarte/Sternway/internal/verdict"
)

const (
	freshness    = 30 * time.Second
	beforeWindow = 2 * time.Minute
	largestBody  = 1 << 20
)

type Names struct {
	Requests    string
	StatusLabel string
	Duration    string
}

type Version struct {
	Application string
	Version     string
	Digest      string
}

type Question struct {
	Names       Names
	Version     Version
	SinceStart  time.Duration
	SinceLast   time.Duration
	Approved    *Version
	ApprovedEnd time.Time
}

type Prometheus struct {
	address string
	client  *http.Client
}

func NewPrometheus(address string, timeout time.Duration) (*Prometheus, error) {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Scheme != "http" || parsed.Host == "" {
		return nil, errors.New("the address of Prometheus must be like http://address:port")
	}
	return &Prometheus{address: strings.TrimRight(address, "/"), client: &http.Client{Timeout: timeout}}, nil
}

// Read returns nil without an error when Prometheus answers but has no numbers of the version.
func (p *Prometheus) Read(ctx context.Context, question Question) (*verdict.Evidence, error) {
	selector := question.Version.selector()
	now := time.Time{}
	copies, err := p.query(ctx, fmt.Sprintf(`count(timestamp(up{%[1]s}) > time() - %[2]d and up{%[1]s} == 1)`, selector, int(freshness.Seconds())), now)
	if err != nil || copies == nil {
		return nil, err
	}
	requests, err := p.query(ctx, fmt.Sprintf(`sum(increase(%s{%s}[%s]))`, question.Names.Requests, selector, seconds(question.SinceStart)), now)
	if err != nil {
		return nil, err
	}
	if requests == nil || *requests == 0 {
		return &verdict.Evidence{}, nil
	}
	recent, err := p.measure(ctx, question.Names, selector, question.SinceLast, now)
	if err != nil || recent == nil {
		return nil, err
	}
	evidence := &verdict.Evidence{Requests: *requests, Now: *recent}
	if question.Approved != nil {
		evidence.Before, err = p.measure(ctx, question.Names, question.Approved.selector(), beforeWindow, question.ApprovedEnd)
		if err != nil {
			return nil, err
		}
	}
	return evidence, nil
}

func (p *Prometheus) measure(ctx context.Context, names Names, selector string, window time.Duration, at time.Time) (*verdict.Measurement, error) {
	errorPercent, err := p.query(ctx, fmt.Sprintf(
		`100 * (sum(increase(%[1]s{%[2]s, %[3]s=~"5.."}[%[4]s])) or vector(0)) / sum(increase(%[1]s{%[2]s}[%[4]s]))`,
		names.Requests, selector, names.StatusLabel, seconds(window)), at)
	if err != nil || errorPercent == nil {
		return nil, err
	}
	time95, err := p.query(ctx, fmt.Sprintf(`histogram_quantile(0.95, sum by (le) (increase(%s{%s}[%s])))`, names.Duration, selector, seconds(window)), at)
	if err != nil || time95 == nil {
		return nil, err
	}
	return &verdict.Measurement{ErrorPercent: *errorPercent, Time95: time.Duration(*time95 * float64(time.Second))}, nil
}

func (p *Prometheus) query(ctx context.Context, expression string, at time.Time) (*float64, error) {
	form := url.Values{"query": {expression}}
	if !at.IsZero() {
		form.Set("time", strconv.FormatInt(at.Unix(), 10))
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, p.address+"/api/v1/query", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := p.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, largestBody))
	if err != nil {
		return nil, err
	}

	var answer struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Result []struct {
				Value [2]any `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return nil, fmt.Errorf("prometheus answered %d with something that is not JSON", response.StatusCode)
	}
	if response.StatusCode != http.StatusOK || answer.Status != "success" {
		return nil, fmt.Errorf("prometheus answered %d: %s", response.StatusCode, answer.Error)
	}
	if len(answer.Data.Result) == 0 {
		return nil, nil
	}
	if len(answer.Data.Result) > 1 {
		return nil, fmt.Errorf("prometheus answered %d series instead of one", len(answer.Data.Result))
	}
	text, ok := answer.Data.Result[0].Value[1].(string)
	if !ok {
		return nil, errors.New("prometheus answered a value that is not a number")
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return nil, err
	}
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
		return nil, nil
	}
	return &value, nil
}

func (v Version) selector() string {
	return fmt.Sprintf("application=%q, version=%q, digest=%q", v.Application, v.Version, v.Digest)
}

func seconds(duration time.Duration) string {
	return fmt.Sprintf("%ds", int(duration.Seconds()))
}
