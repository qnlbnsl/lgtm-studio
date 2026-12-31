package machines

import (
	"google.golang.org/protobuf/proto"
	"testing"
	"time"
)

func TestResourceWindow(t *testing.T) {
	now := time.Now()
	age := now.Add(-time.Second)
	p := Pressure{CPU: proto.Uint32(12), Memory: proto.Uint32(35), Disk: proto.Uint32(1), At: &age, Reserved: 2, Window: 12}
	if got := p.Capacity("balanced", "", 18, 32<<30, now); got != 10 {
		t.Fatalf("reserved threads and shared budget: %d", got)
	}
	if got := p.Capacity("balanced", "low", 18, 32<<30, now); got != 6 {
		t.Fatal(got)
	}
	if got := p.Capacity("balanced", "maximum", 18, 32<<30, now); got != 10 {
		t.Fatal("import exceeded machine", got)
	}
	for _, field := range []**uint32{&p.CPU, &p.Memory, &p.Disk} {
		old := *field
		*field = proto.Uint32(96)
		if got := p.Capacity("balanced", "", 18, 32<<30, now); got != 0 {
			t.Fatal("ignored pressure", got)
		}
		*field = old
	}
	if got := p.Capacity("balanced", "", 18, 32<<30, now.Add(time.Minute)); got != 2 {
		t.Fatal("stale reading", got)
	}
	if got := p.Capacity("balanced", "", 18, 32<<30, now); got > p.Window {
		t.Fatal("exceeded ramp", got)
	}
	if got := p.Next("balanced", 0); got != 2 {
		t.Fatal("idle heat accumulated", got)
	}
	if got := p.Next("balanced", 12); got != 14 {
		t.Fatal("did not grow gradually", got)
	}
	p.CPU = proto.Uint32(80)
	if got := p.Next("balanced", 12); got >= 12 {
		t.Fatal("did not shrink", got)
	}
}

func TestMaximumLeavesHeadroom(t *testing.T) {
	now := time.Now()
	p := Pressure{CPU: proto.Uint32(35), Memory: proto.Uint32(45), Disk: proto.Uint32(4), Reserved: 2, Window: 100, At: &now}
	if n := p.Capacity("maximum", "", 22, 32<<30, now); n != 18 {
		t.Fatal("lost the core or ten percent reserve", n)
	}
	if n := p.Capacity("maximum", "", 22, 10<<30, now); n != 9 {
		t.Fatal("memory reserve", n)
	}
	p.WorkerCores = 4
	if n := p.Capacity("maximum", "", 4, 32<<30, now); n != 3 {
		t.Fatal("double counted guest reservation", n)
	}
	for _, test := range []struct {
		field **uint32
		at    uint32
	}{{&p.CPU, 90}, {&p.Memory, 90}, {&p.Disk, 30}} {
		v := *test.field
		*test.field = proto.Uint32(test.at)
		if n := p.Capacity("maximum", "", 22, 32<<30, now); n != 0 {
			t.Fatal("admitted at limit", n)
		}
		if n := p.Capacity("maximum", "", 22, 32<<30, now.Add(time.Minute)); n != 0 {
			t.Fatal("aging an unsafe sample released more starts", n)
		}
		*test.field = v
	}
}

func TestImportShareDoesNotLimitTheHost(t *testing.T) {
	now := time.Now()
	p := Pressure{At: &now, Window: 20, CPU: proto.Uint32(50), Memory: proto.Uint32(65)}
	if got := p.Capacity("balanced", "low", 20, 32<<30, now); got != 8 {
		t.Fatalf("low budget blocked by other work: %d", got)
	}
	p.Memory = proto.Uint32(75)
	if p.Delay("balanced", 0) != "" || p.Delay("balanced", 1) == "" {
		t.Fatal("background load must allow exactly one worker")
	}
	p.Memory = proto.Uint32(90)
	if p.Delay("balanced", 0) == "" {
		t.Fatal("idle exception exhausted the reserve")
	}
}
