package pd

import (
	"fmt"
	"slices"
	"time"
)

// Stats holds call timing and retry counts for one run.
type Stats struct {
	Requests    int // get calls that sent at least one attempt
	Attempts    int // HTTP requests sent
	OK          int // 2xx attempts
	Retried429  int // attempts that were followed by a wait, by cause
	Retried5xx  int
	RetriedNet  int
	OKLatencies []time.Duration // latency of each 2xx attempt
	Backoff     time.Duration   // total time actually slept, jitter included
}

// Summary returns the three "stats:" lines printed by --stats.
func (s Stats) Summary() []string {
	retried := s.Retried429 + s.Retried5xx + s.RetriedNet
	lines := []string{
		fmt.Sprintf("stats: requests=%d attempts=%d ok=%d retried=%d (429=%d, 5xx=%d, network=%d)",
			s.Requests, s.Attempts, s.OK, retried, s.Retried429, s.Retried5xx, s.RetriedNet),
	}
	if len(s.OKLatencies) == 0 {
		lines = append(lines, "stats: ok latency n/a")
	} else {
		l := slices.Clone(s.OKLatencies)
		slices.Sort(l)
		n := len(l)
		median := l[n/2]
		if n%2 == 0 {
			median = (l[n/2-1] + l[n/2]) / 2
		}
		lines = append(lines, fmt.Sprintf("stats: ok latency min=%s median=%s max=%s",
			ms(l[0]), ms(median), ms(l[n-1])))
	}
	lines = append(lines, fmt.Sprintf("stats: backoff total=%.1fs", s.Backoff.Seconds()))
	return lines
}

func ms(d time.Duration) string { return d.Round(time.Millisecond).String() }
