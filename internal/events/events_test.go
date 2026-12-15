package events

import "testing"

func TestBusRecentAndSubscribe(t *testing.T) {
	b := New(3, nil)
	var got []string
	unsub := b.Subscribe(func(e Event) { got = append(got, e.Type) })
	for _, typ := range []string{"a", "b", "c", "d"} {
		b.Publish(Event{Type: typ})
	}
	unsub()
	b.Publish(Event{Type: "e"})
	if len(got) != 4 {
		t.Errorf("subscriber saw %v", got)
	}
	recent := b.Recent(0)
	if len(recent) != 3 || recent[0].Type != "e" || recent[2].Type != "c" {
		t.Fatalf("recent = %+v", recent)
	}
	if recent[0].ID != 5 || recent[0].Level != Info || recent[0].Time.IsZero() {
		t.Errorf("defaults not filled: %+v", recent[0])
	}
	if r := b.Recent(1); len(r) != 1 || r[0].Type != "e" {
		t.Errorf("limit: %+v", r)
	}
	var nilBus *Bus
	nilBus.Publish(Event{Type: "x"})
	if len(nilBus.Recent(5)) != 0 {
		t.Error("nil bus remembered")
	}
}
