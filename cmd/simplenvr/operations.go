package main

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

// Long-running requests report here, so any open page can show what is going on and how
// it ended, also after a reload or when a proxy stopped waiting for the answer.

type operationState string

const (
	operationRunning operationState = "running"
	operationDone    operationState = "done"
	operationWarning operationState = "warning"
	operationFailed  operationState = "error"

	// operationHeader tells the page that its notifications show the outcome of this request.
	operationHeader = "X-SimpleNVR-Operation"

	finishedOperationAge   = 10 * time.Minute
	finishedOperationLimit = 10
)

type operationView struct {
	ID     string         `json:"id"`
	Title  string         `json:"title"`
	State  operationState `json:"state"`
	Detail string         `json:"detail"`
	Done   int            `json:"done"`
	Total  int            `json:"total"`
}

type operation struct {
	tracker  *operationTracker
	view     operationView
	finished time.Time
}

type operationTracker struct {
	mu  sync.Mutex
	ops []*operation
	now func() time.Time
}

func newOperationTracker() *operationTracker { return &operationTracker{now: time.Now} }

var operations = newOperationTracker()

func (t *operationTracker) start(title string) *operation {
	op := &operation{tracker: t, view: operationView{ID: generateID("", time.Time{}), Title: title, State: operationRunning, Detail: "Waiting to start"}}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ops = append(t.ops, op)
	return op
}

func (op *operation) progress(done, total int, detail string) {
	op.tracker.mu.Lock()
	defer op.tracker.mu.Unlock()
	op.view.Done, op.view.Total, op.view.Detail = done, total, detail
}

// finish keeps the outcome for a while. An empty text drops the operation instead, for
// requests whose own answer already told the user.
func (op *operation) finish(state operationState, text string) {
	op.tracker.mu.Lock()
	defer op.tracker.mu.Unlock()
	op.view.State, op.view.Detail, op.finished = state, text, op.tracker.now()
	op.tracker.prune()
}

// finishUnwatched keeps the outcome only when the browser did not wait for the answer.
func finishUnwatched(op *operation, r *http.Request, failures int, text string) {
	switch {
	case r.Context().Err() == nil:
		op.finish(operationDone, "")
	case failures > 0:
		op.finish(operationWarning, text+" Some files could not be deleted. Run it again to retry.")
	default:
		op.finish(operationDone, text)
	}
}

func (t *operationTracker) prune() {
	finished := 0
	for _, op := range t.ops {
		if op.view.State != operationRunning && op.view.Detail != "" {
			finished++
		}
	}
	kept := t.ops[:0]
	for _, op := range t.ops {
		if op.view.State != operationRunning {
			if op.view.Detail == "" {
				continue
			}
			if finished > finishedOperationLimit || t.now().Sub(op.finished) > finishedOperationAge {
				finished--
				continue
			}
		}
		kept = append(kept, op)
	}
	clear(t.ops[len(kept):])
	t.ops = kept
}

func (t *operationTracker) list() []operationView {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prune()
	views := make([]operationView, 0, len(t.ops))
	for _, op := range t.ops {
		views = append(views, op.view)
	}
	return views
}

func operationsHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"operations": operations.list()})
}
