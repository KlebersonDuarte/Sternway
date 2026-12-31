package traffic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const (
	professionalName = "Synthetic Professional"
	clientName       = "Synthetic Client"
	clientEmail      = "synthetic.client@example.com"
)

type people struct {
	professional int
	client       int
}

type registry struct {
	mutex sync.Mutex
	known *people
}

type person struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type slot struct {
	Start string `json:"start"`
}

func (t *Traffic) consultAvailability(ctx context.Context) (people, string, []slot) {
	who, found := t.findPeople(ctx)
	if !found {
		return people{}, "", nil
	}
	day := time.Now().AddDate(0, 0, 2+rand.IntN(28)).Format(time.DateOnly)
	var availability struct {
		Slots []slot `json:"slots"`
	}
	status := t.get(ctx, fmt.Sprintf("/professionals/%d/availability?date=%s", who.professional, day), &availability)
	if status == http.StatusNotFound {
		t.forgetPeople()
	}
	return who, day, availability.Slots
}

func (t *Traffic) bookAndCancel(ctx context.Context) {
	who, day, slots := t.consultAvailability(ctx)
	if len(slots) == 0 {
		return
	}

	booking := map[string]any{
		"professional_id": who.professional,
		"client_id":       who.client,
		"start":           day + "T" + slots[rand.IntN(len(slots))].Start,
	}
	var appointment struct {
		ID int `json:"id"`
	}
	if t.post(ctx, "/appointments", booking, &appointment) != http.StatusCreated {
		return
	}
	t.post(ctx, "/appointments", booking, nil)
	t.get(ctx, fmt.Sprintf("/appointments/%d", appointment.ID), nil)
	t.post(ctx, fmt.Sprintf("/appointments/%d/cancel", appointment.ID), nil, nil)
}

func (t *Traffic) findPeople(ctx context.Context) (people, bool) {
	t.people.mutex.Lock()
	defer t.people.mutex.Unlock()
	if t.people.known != nil {
		return *t.people.known, true
	}

	professional := t.findOrCreate(ctx, "/professionals", professionalName, map[string]any{
		"name": professionalName, "work_days": []int{0, 1, 2, 3, 4, 5, 6},
	}, func(p person) bool { return p.Name == professionalName })
	if professional == 0 {
		return people{}, false
	}
	client := t.findOrCreate(ctx, "/clients", clientEmail, map[string]any{
		"name": clientName, "email": clientEmail,
	}, func(p person) bool { return p.Email == clientEmail })
	if client == 0 {
		return people{}, false
	}

	t.people.known = &people{professional: professional, client: client}
	return *t.people.known, true
}

func (t *Traffic) findOrCreate(ctx context.Context, path, search string, body any, same func(person) bool) int {
	var page struct {
		Items []person `json:"items"`
	}
	if t.get(ctx, path+"?search="+url.QueryEscape(search), &page) != http.StatusOK {
		return 0
	}
	for _, candidate := range page.Items {
		if same(candidate) {
			return candidate.ID
		}
	}
	var created person
	if t.post(ctx, path, body, &created) != http.StatusCreated {
		return 0
	}
	return created.ID
}

func (t *Traffic) forgetPeople() {
	t.people.mutex.Lock()
	defer t.people.mutex.Unlock()
	t.people.known = nil
}

func (t *Traffic) get(ctx context.Context, path string, answer any) int {
	return t.send(ctx, http.MethodGet, path, nil, answer)
}

func (t *Traffic) post(ctx context.Context, path string, body, answer any) int {
	content, err := json.Marshal(body)
	if err != nil {
		return 0
	}
	return t.send(ctx, http.MethodPost, path, bytes.NewReader(content), answer)
}

func (t *Traffic) send(ctx context.Context, method, path string, body io.Reader, answer any) int {
	request, err := http.NewRequestWithContext(ctx, method, t.config.URL+path, body)
	if err != nil {
		t.tally.add("unanswered")
		return 0
	}
	request.Host = t.config.Host
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "sternway-traffic")

	response, err := t.client.Do(request)
	if err != nil {
		t.tally.add("unanswered")
		return 0
	}
	defer response.Body.Close()
	content, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		t.tally.add("unanswered")
		return 0
	}

	t.tally.add(fmt.Sprintf("%dxx", response.StatusCode/100))
	if answer != nil && response.StatusCode < 300 && json.Unmarshal(content, answer) != nil {
		return 0
	}
	return response.StatusCode
}
