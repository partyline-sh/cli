package jobs

import (
	"strings"
	"sync"
	"testing"
)

// Two processes save the same run (the runner and its supervisor). Every read in between must see
// a whole record: a reader that hits a half-written file reports the run as missing.
func TestSaveFromTwoWritersNeverPublishesAHalfRecord(t *testing.T) {
	s := Store{Root: t.TempDir()}
	run := Run{ID: "run-x", JobID: "github.com/o/r#news", Reason: strings.Repeat("x", 64<<10)}
	if err := s.Save(run); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var writers sync.WaitGroup
	for w := 0; w < 4; w++ {
		writers.Add(1)
		go func() {
			defer writers.Done()
			for {
				select {
				case <-stop:
					return
				default:
					_ = s.Save(run)
				}
			}
		}()
	}
	for i := 0; i < 2000; i++ {
		if _, err := s.Peek(run.JobID, run.ID); err != nil {
			close(stop)
			writers.Wait()
			t.Fatalf("read %d during concurrent saves: %v", i, err)
		}
	}
	close(stop)
	writers.Wait()
}
