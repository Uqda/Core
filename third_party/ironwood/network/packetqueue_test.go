package network

import (
	"testing"
	"time"
)

func queued(count, size int, age time.Duration) *packetQueue {
	q := new(packetQueue)
	for range count {
		q.push(&traffic{payload: make([]byte, size)})
	}
	for d := range q.dests {
		for s := range q.dests[d].sources {
			for i := range q.dests[d].sources[s].infos {
				q.dests[d].sources[s].infos[i].time = time.Now().Add(-age)
			}
		}
	}
	return q
}

func remaining(q *packetQueue) (count int) {
	for {
		if _, ok := q.pop(); !ok {
			return count
		}
		count++
	}
}

func TestQueueTrim(t *testing.T) {
	const size = 60000
	burst := config{peerMaxMessageSize: 131070, queueBurstSize: 4 << 20, queueMaxDelay: time.Minute}
	plain := config{peerMaxMessageSize: 131070}
	for _, tc := range []struct {
		name  string
		c     config
		count int
		age   time.Duration
		want  int
	}{
		{"a burst on a fast link is kept", burst, 32, 0, 32},
		{"waiting packets are dropped on a slow link", burst, 32, 2 * time.Minute, 2},
		{"the burst size is a hard limit", burst, 100, 0, 69},
		{"without the option the limit is unchanged", plain, 32, 0, 2},
	} {
		q := queued(tc.count, size, tc.age)
		q.trim(&tc.c)
		if got := remaining(q); got != tc.want {
			t.Errorf("%s: %d packets left, want %d", tc.name, got, tc.want)
		}
	}
}
