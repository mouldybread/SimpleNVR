package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOperationTrackerKeepsOutcomesForAWhile(t *testing.T) {
	now := time.Unix(1000, 0)
	tracker := newOperationTracker()
	tracker.now = func() time.Time { return now }
	running := tracker.start("Running")
	tracker.start("Answered").finish(operationDone, "")
	for i := 0; i < finishedOperationLimit+3; i++ {
		tracker.start("Finished").finish(operationWarning, "text")
	}
	if got := tracker.list(); len(got) != finishedOperationLimit+1 || got[0].Title != "Running" || got[0].State != operationRunning {
		t.Fatal(got)
	}
	running.progress(2, 5, "half way")
	now = now.Add(finishedOperationAge + time.Second)
	if got := tracker.list(); len(got) != 1 || got[0].Done != 2 || got[0].Total != 5 || got[0].Detail != "half way" {
		t.Fatal("running operation lost or finished ones kept", got)
	}
}

func TestUnwatchedOutcomeIsKept(t *testing.T) {
	tracker := newOperationTracker()
	ctx, cancel := context.WithCancel(context.Background())
	r := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)
	finishUnwatched(tracker.start("a"), r, 1, "answered")
	cancel()
	finishUnwatched(tracker.start("b"), r, 0, "good")
	finishUnwatched(tracker.start("c"), r, 1, "bad")
	got := tracker.list()
	if len(got) != 2 || got[0].State != operationDone || got[0].Detail != "good" || got[1].State != operationWarning {
		t.Fatal(got)
	}
}

func TestOperationsHandlerAlwaysReturnsAList(t *testing.T) {
	previous := operations
	operations = newOperationTracker()
	t.Cleanup(func() { operations = previous })
	w := httptest.NewRecorder()
	operationsHandler(w, httptest.NewRequest(http.MethodGet, "/api/operations", nil))
	var got map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || string(got["operations"]) != "[]" {
		t.Fatal(w.Body.String(), err)
	}
}
