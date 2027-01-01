package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func syntheticEventHistory(count int) *NVR {
	n := &NVR{cameras: map[string]*Camera{}, cameraOrder: []string{}, events: make([]Event, count)}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range n.events {
		start := base.Add(time.Duration(i) * time.Minute)
		n.events[i] = Event{ID: fmt.Sprintf("event-%06d", i), CameraName: "Front gate", Label: "Motion detected", StartTime: start, Duration: 15, CreatedAt: start.Add(time.Second)}
	}
	return n
}

func BenchmarkEventPersistence(b *testing.B) {
	for _, count := range []int{100, 1000, 10000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			path := filepath.Join(b.TempDir(), "cameras.json")
			n := syntheticEventHistory(count)
			// Seed an identical primary so every measured save validates and backs it up.
			if err := n.saveAt(path); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if err := n.saveAt(path); err != nil {
					b.Fatal(err)
				}
			}
			b.StopTimer()
			var written int64
			for _, target := range []string{path, path + ".bak"} {
				info, err := os.Stat(target)
				if err != nil {
					b.Fatal(err)
				}
				written += info.Size()
			}
			b.ReportMetric(float64(written), "written-B/op")
		})
	}
}

func TestEventPersistenceReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cameras.json")
	n := syntheticEventHistory(100)
	legacy, err := json.MarshalIndent(persistedDocumentFile{persistedDocument{persistedState{n.cameras, n.cameraOrder, n.events}, recordingFilesystemCeiling.get()}, esphomeEnabled.get()}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	legacy = append(legacy, '\n')
	if err := os.WriteFile(path, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	restore := func(target string, want []Event) {
		t.Helper()
		restored := &NVR{}
		if err := restored.loadAt(target); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(restored.events, want) || restored.eventRevision == 0 {
			t.Fatal("restore lost history or validator revision")
		}
	}
	restore(path, n.events)
	next := syntheticEventHistory(101)
	injected := errors.New("reject primary")
	err = next.saveAtWithWriter(path, func(target string, raw []byte) error {
		if target == path {
			return injected
		}
		return atomicWrite(target, raw)
	})
	if !errors.Is(err, injected) {
		t.Fatal(err)
	}
	exact := func(target string, want []byte) {
		t.Helper()
		got, err := os.ReadFile(target)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("unexpected bytes at %s: %v", target, err)
		}
	}
	exact(path, legacy)
	exact(path+".bak", legacy)
	if err := next.saveAt(path); err != nil {
		t.Fatal(err)
	}
	exact(path+".bak", legacy)
	restore(path+".bak", n.events)
	restore(path, next.events)
	current, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, current); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(current, append(compact.Bytes(), '\n')) {
		t.Fatal("expected compact primary with one trailing newline")
	}
	if err := n.saveAt(path); err != nil {
		t.Fatal(err)
	}
	exact(path+".bak", current)
	restore(path+".bak", next.events)
	corrupt := append(append([]byte(nil), current...), []byte("{}")...)
	if err := os.WriteFile(path, corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	if err := n.saveAt(path); err == nil {
		t.Fatal("overwrote invalid primary")
	}
	exact(path, corrupt)
	exact(path+".bak", current)
}

func TestEventPersistenceConcurrentSaves(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cameras.json")
	n := syntheticEventHistory(100)
	var wg sync.WaitGroup
	for _, event := range syntheticEventHistory(108).events[100:] {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n.mu.Lock()
			n.events = append(n.events, event)
			n.eventRevision++
			n.mu.Unlock()
			if err := n.saveAt(path); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	for _, target := range []string{path, path + ".bak"} {
		raw, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		state, err := decodeState(raw)
		if err != nil {
			t.Fatal(err)
		}
		if len(state.Events) < 101 || len(state.Events) > 108 || (target == path && len(state.Events) != 108) || !reflect.DeepEqual(state.Events, n.events[:len(state.Events)]) {
			t.Fatal("inconsistent history", target)
		}
	}
}
