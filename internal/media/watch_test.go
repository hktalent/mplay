package media

import (
	"testing"
	"time"
)

func TestWatchStatusReady(t *testing.T) {
	dir := t.TempDir()
	l := NewLibrary(t.TempDir(), func() []string { return []string{dir} })
	defer func() {
		l.watchMu.Lock()
		if l.watcher != nil {
			_ = l.watcher.Close()
		}
		l.watchMu.Unlock()
	}()

	deadline := 0
	for {
		st := l.WatchStatus()
		if st.Enabled {
			if st.Roots != 1 || st.Directories < 1 || st.DebounceMS != 900 {
				t.Fatalf("watch status = %#v", st)
			}
			return
		}
		deadline++
		if deadline > 100 {
			t.Fatalf("watcher never ready: %#v", st)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
