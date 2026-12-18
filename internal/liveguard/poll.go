package liveguard

import "time"

// PollResult is the outcome of an event/poll wait replacing a fixed
// pause (Codex PR6 speed experiment: poll every 10 ms, max ~245 ms,
// proceed as soon as the target field is confirmed focused in the
// same window; final post-action control stays).
type PollResult struct {
	Ready   bool
	Stopped bool // hard stop: window change / cancel / ambiguity
	Elapsed time.Duration
	Checks  int
}

// PollUntil calls check immediately, then every interval until
// ready, stopped, or max elapsed. sleep is injectable for
// simulated latency tests; production passes time.Sleep.
func PollUntil(check func() (ready, stop bool), interval, max time.Duration, sleep func(time.Duration)) PollResult {
	if interval <= 0 {
		interval = 10 * time.Millisecond
	}
	if sleep == nil {
		sleep = time.Sleep
	}
	var elapsed time.Duration
	for {
		ready, stop := check()
		res := PollResult{Ready: ready, Stopped: stop, Elapsed: elapsed}
		res.Checks = int(elapsed/interval) + 1
		if ready || stop || elapsed >= max {
			return res
		}
		sleep(interval)
		elapsed += interval
	}
}
