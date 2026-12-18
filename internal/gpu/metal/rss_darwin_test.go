//go:build darwin

package metal

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
)

func vmStats() string {
	if os.Getenv("ETCH_VMMAP") != "1" {
		out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(os.Getpid())).Output()
		if err != nil {
			return err.Error()
		}
		v, _ := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
		return fmt.Sprintf("rss=%.2f MiB", v/1024.0)
	}
	out, err := exec.Command("vmmap", "-summary", strconv.Itoa(os.Getpid())).Output()
	if err != nil {
		return err.Error()
	}
	var fp, ioa, unm string
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "Physical footprint:") {
			fp = strings.TrimSpace(strings.TrimPrefix(line, "Physical footprint:"))
		} else if strings.HasPrefix(line, "IOAccelerator (graphics)") {
			f := strings.Fields(line)
			if len(f) >= 5 {
				ioa = f[3] + "/" + f[4]
			}
		} else if strings.HasPrefix(line, "owned unmapped (graphics)") {
			f := strings.Fields(line)
			if len(f) >= 6 {
				unm = f[4] + "/" + f[5] + " (" + f[len(f)-1] + ")"
			}
		}
	}
	return fmt.Sprintf("footprint=%-8s IOAccel=%-12s ownedUnmappedGfx=%s", fp, ioa, unm)
}

func makeS4Scene() *scene.GPUScene {
	const W, H = 2560, 1600
	sc := testScene(W, H, 1)
	sc.ClearColor = [4]float32{0.05, 0.06, 0.08, 1}
	for i := range 1500 {
		col := float32((i % 25) * 100)
		row := float32((i / 25) * 26)
		w, h := float32(92), float32(22)
		fl := scene.FlagOpaqueRect
		if i%5 == 4 {
			fl = scene.FlagRadii4Packed | scene.FlagSquircle
		}
		sc.Items = append(sc.Items, scene.Item{
			Geom: [4]float32{col, row, w, h},
			Color0: [4]float32{
				float32(20+(i*13)%180) / 255.0,
				float32(30+(i*29)%180) / 255.0,
				float32(50+(i*47)%180) / 255.0,
				1,
			},
			Kind:    scene.PackItemKind(scene.KindRect, 0, 0),
			ClipIdx: scene.ClipNone,
			Extra0:  testRadii4(6, 6, 6, 6),
			XFFlags: scene.PackXFFlags(0, fl),
		})
	}
	addTestBounds(sc)
	return sc
}

func TestMetalRSSFootprintAndTransientHygiene(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping RSS footprint audit under -short")
	}
	t.Logf("%-38s %s", "0. start", vmStats())
	dev, err := NewDevice()
	if err != nil {
		t.Fatalf("NewDevice: %v", err)
	}
	defer dev.Close()
	t.Logf("%-38s %s", "1. after NewDevice", vmStats())

	r, err := newOffscreenMode(dev, 2560, 1600, 2, false)
	if err != nil {
		t.Fatalf("newOffscreenMode: %v", err)
	}
	defer r.Destroy()
	t.Logf("%-38s %s", "2. after NewOffscreenRenderer", vmStats())

	sc := makeS4Scene()
	plan := compileTestPlan(r, sc, scene.CullGPU, false)
	for f := range maxInFlight {
		if _, err := r.Render(sc, plan, gpu.Resources{}); err != nil {
			t.Fatalf("Render[%d]: %v", f, err)
		}
		if err := r.Present(); err != nil {
			t.Fatalf("Present[%d]: %v", f, err)
		}
		if f == 0 {
			t.Logf("%-38s %s", "3. after 1st S4 Render+Present", vmStats())
		}
		r.curSlot = (r.curSlot + 1) % maxInFlight
	}
	t.Logf("%-38s %s", fmt.Sprintf("4. after %d slots S4 Render", maxInFlight), vmStats())

	// Image-free S4 scene must not eagerly allocate per-slot 128 KiB texSlotMap or unused curve/brush pools.
	for i := range maxInFlight {
		if r.slots[i].texSlotMap.buf != 0 {
			t.Fatalf("slot[%d].texSlotMap unexpectedly allocated for image-free scene", i)
		}
		if r.slots[i].curveShapes.buf != 0 || r.slots[i].brushes.buf != 0 || r.slots[i].gradStops.buf != 0 {
			t.Fatalf("slot[%d] unexpectedly allocated unused curve/brush pools", i)
		}
	}

	// Large (>1 MiB) Readback must release readbackBuf immediately so a one-shot screenshot never pins 16+ MiB.
	buf := make([]byte, 2560*1600*4)
	if _, _, _, ok := r.Readback(buf); !ok {
		t.Fatal("Readback failed")
	}
	if r.readbackBuf.buf != 0 {
		t.Fatalf("large Readback leaked readbackBuf (%d bytes)", r.readbackBuf.capBytes)
	}
	t.Logf("%-38s %s", "5. after 2560x1600 Readback", vmStats())

	// Hidden residency must mark slot buffers volatile and clear transient targets, then recover cleanly on Active.
	r.SetResidency(gpu.ResidencyHidden)
	if r.slots[0].items.buf != 0 && !r.slots[0].items.volatile {
		t.Fatal("expected slot[0].items to be marked volatile under ResidencyHidden")
	}
	r.SetResidency(gpu.ResidencyActive)
	if _, err := r.Render(sc, plan, gpu.Resources{}); err != nil {
		t.Fatalf("Render after Hidden->Active: %v", err)
	}
	if err := r.Present(); err != nil {
		t.Fatalf("Present after Hidden->Active: %v", err)
	}
	t.Logf("%-38s %s", "6. after Hidden->Active recovery", vmStats())
}
