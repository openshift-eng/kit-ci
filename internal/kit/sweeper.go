package kit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"

	"github.com/openshift-eng/kubernetes-integration-testing/daemon/client"
	"github.com/openshift-eng/kubernetes-integration-testing/daemon/state"
)

// A Sweeper retires a group execution's clusters: the ones carrying
// its run id. It never wakes a daemon up — none running means none
// left to sweep.
type Sweeper struct {
	// Keep lists the matched clusters instead of destroying them.
	Keep bool

	mu     sync.Mutex
	daemon *client.Client
}

// Sweep destroys the clusters of runID, or only lists them when
// keeping. What failed to die is said alongside the names.
func (s *Sweeper) Sweep(ctx context.Context, runID string) ([]string, error) {
	daemon, err := s.connect(ctx)
	if err != nil {
		return nil, err
	}
	if daemon == nil {
		return nil, nil
	}

	matched, err := daemon.List(ctx, SelectorFor(runID))
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(matched))
	for _, cluster := range matched {
		names = append(names, cluster.Name)
	}
	if s.Keep {
		return names, nil
	}

	var failed []error
	for _, name := range names {
		if err := daemon.Destroy(ctx, name); err != nil {
			failed = append(failed, fmt.Errorf("destroying %s: %w", name, err))
		}
	}
	return names, errors.Join(failed...)
}

// connect reaches the daemon on first use and keeps it. None running
// is no error: nil, and the sweep no-ops. A failure is not sticky.
func (s *Sweeper) connect(ctx context.Context) (*client.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.daemon != nil {
		return s.daemon, nil
	}

	paths, err := state.DefaultPaths()
	if err != nil {
		return nil, fmt.Errorf("locating the kit daemon's state: %w", err)
	}
	// The instance lock is proof of a live daemon.
	if !state.InstanceHeld(paths) {
		return nil, nil
	}

	var opts []client.Option
	if bin := os.Getenv("KIT_BINARY"); bin != "" {
		opts = append(opts, client.WithBinary(bin))
	} else if bin, err := exec.LookPath("kit"); err == nil {
		opts = append(opts, client.WithBinary(bin))
	}
	daemon, err := client.Connect(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("reaching the kit daemon: %w", err)
	}
	s.daemon = daemon
	return daemon, nil
}
