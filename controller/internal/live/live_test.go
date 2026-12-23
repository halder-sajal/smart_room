package live

import (
	"errors"
	"sync"
	"testing"
)

func TestFanOut(t *testing.T) {
	h := New(10, 4)
	a, _ := h.Subscribe()
	b, _ := h.Subscribe()
	h.Publish("x", map[string]int{"n": 1})
	for _, s := range []*Sub{a, b} {
		ev := <-s.C
		if ev.Type != "x" || string(ev.Data) != `{"n":1}` || ev.ID != 1 {
			t.Fatalf("%+v", ev)
		}
	}
	a.Close()
	a.Close()
	h.Publish("y", 2)
	if _, open := <-a.C; open {
		t.Fatal("closed subscriber got an event")
	}
	if ev := <-b.C; ev.ID != 2 {
		t.Fatal(ev)
	}
}

func TestSlowSubscriberIsDropped(t *testing.T) {
	h := New(10, 2)
	slow, _ := h.Subscribe()
	fast, _ := h.Subscribe()
	for i := 0; i < 3; i++ {
		h.Publish("x", i)
		<-fast.C
	}
	n := 0
	for range slow.C {
		n++
	}
	if n != 2 || h.Dropped() != 1 || h.Subscribers() != 1 {
		t.Fatalf("got %d, dropped %d, subs %d", n, h.Dropped(), h.Subscribers())
	}
	slow.Close() // after a drop, still safe
}

func TestLimitAndNilHub(t *testing.T) {
	h := New(1, 1)
	h.Subscribe()
	if _, err := h.Subscribe(); !errors.Is(err, ErrFull) {
		t.Fatal(err)
	}
	var none *Hub
	none.Publish("x", 1) // a model without a hub
}

func TestConcurrent(t *testing.T) {
	h := New(100, 1000)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			s, _ := h.Subscribe()
			for j := 0; j < 50; j++ {
				select {
				case <-s.C:
				default:
				}
			}
			s.Close()
		}()
		go func(i int) { defer wg.Done(); h.Publish("x", i) }(i)
	}
	wg.Wait()
}

func TestCloseAll(t *testing.T) {
	h := New(10, 1)
	a, _ := h.Subscribe()
	h.CloseAll()
	if _, open := <-a.C; open || h.Subscribers() != 0 {
		t.Fatal("not closed")
	}
	a.Close()
}
