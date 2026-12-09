package winserver

import (
	"sync"
	"testing"
)

func TestHub_ConcurrentEmitAndSubscribe(t *testing.T) {
	hub := NewHub()
	client := make(chan []byte, 8192)
	hub.mu.Lock()
	hub.clients[client] = struct{}{}
	hub.mu.Unlock()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				hub.Emit("test:event", map[string]int{"n": n, "j": j})
			}
		}(i)
	}
	wg.Wait()

	if hub.ClientCount() != 1 {
		t.Fatalf("客户端数量应保持 1, got %d", hub.ClientCount())
	}
	if len(client) == 0 {
		t.Fatal("应收到至少一条事件")
	}
}

func TestHub_ReplaysHistoryAfterLastEventID(t *testing.T) {
	hub := NewHub()
	// 预置两个历史事件
	hub.Emit("first", 1)
	hub.Emit("second", 2)

	hub.mu.RLock()
	history := append([]historyFrame(nil), hub.history...)
	hub.mu.RUnlock()
	if len(history) != 2 {
		t.Fatalf("历史事件数量期望 2, got %d", len(history))
	}
	replay := hub.framesAfterLocked(history[0].id)
	if len(replay) != 1 {
		t.Fatalf("Last-Event-ID 后应补发 1 条, got %d", len(replay))
	}
}
