package main

import "testing"

func TestStartJobReturnsInitialSnapshot(t *testing.T) {
	m := NewJobManager()
	for range 100 {
		job := m.StartJob(t.Context(), 0)
		if job.Status != JobRunning || job.EndedAt != nil {
			t.Errorf("unexpected initial job: %+v", job)
		}
	}
	if err := m.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
}
