package winsys

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// A command that ends by itself takes its console host with it a moment later, and Drain looks at the
// job just then. Many short commands at once make every moment of that likely: none may count as one
// that could not be stopped. What Windows answered on the way is logged, for the day this fails.
func TestJobsWhoseProcessesLeave(t *testing.T) {
	var (
		mu   sync.Mutex
		saw  = map[string]int{}
		runs int
	)
	digits := regexp.MustCompile(`\d+`)
	note := func(what string, err error) {
		mu.Lock()
		defer mu.Unlock()
		saw[what+": "+digits.ReplaceAllString(err.Error(), "N")]++
	}
	// look asks what Drain asks, as fast as it can, until the job is empty.
	look := func(j *Job) {
		ops := jobMemberOps(j.h)
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
			pids, err := queryProcessIDs(j.h, jobListStart)
			if err != nil {
				note("list", err)
			}
			for _, pid := range pids {
				h, err := ops.open(pid)
				if err != nil {
					note("open", err)
					continue
				}
				if _, err := ops.member(h); err != nil {
					note("member", err)
				}
				if _, err := ops.exited(h); err != nil {
					note("wait", err)
				}
				_ = ops.close(h)
			}
			if n, err := j.ActiveProcesses(); err != nil || n == 0 {
				return
			}
		}
	}
	once := func(role string, looked bool) error {
		c := helperCmd(t, role)
		c.SysProcAttr = &windows.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
		p, err := Start(c, Contained)
		if err != nil {
			return err
		}
		var watch sync.WaitGroup
		if looked {
			watch.Go(func() { look(p.Job()) })
		}
		err = p.WaitExit()
		if role == "spawn-exit" || !looked { // as a command's own exit ends its job
			err = errors.Join(err, p.Terminate())
		}
		_ = c.Wait()
		drained, derr := p.Job().Drain()
		watch.Wait()
		if !drained || derr != nil {
			err = errors.Join(err, fmt.Errorf("%s: drained %v: %w", role, drained, derr))
		}
		return errors.Join(err, p.Close())
	}
	end := time.Now().Add(8 * time.Second)
	var all sync.WaitGroup
	for w := range 2 * runtime.GOMAXPROCS(0) {
		all.Go(func() {
			for i := w; time.Now().Before(end); i++ {
				err := once([]string{"exit", "exit", "spawn-exit"}[i%3], i%2 == 0)
				mu.Lock()
				runs++
				mu.Unlock()
				if err != nil {
					t.Error(err)
				}
			}
		})
	}
	all.Wait()
	t.Logf("%d commands", runs)
	for _, k := range slices.Sorted(maps.Keys(saw)) {
		t.Logf("%6d times %s", saw[k], k)
	}
}
