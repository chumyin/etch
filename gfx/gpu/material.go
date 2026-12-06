package gpu

import (
	"fmt"
	"image"
	"math"
	"sort"
	"sync"
	"sync/atomic"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/gfx/scene"
)

// MaxCustomTextures is the maximum number of external textures bound to a single custom shader draw.
const MaxCustomTextures = 4

// MaterialHandle is a lightweight generational reference to a registered
// portable custom Material (fragment shader / SoftwareFrag) in a MaterialRegistry.
type MaterialHandle struct {
	ID  uint16
	Gen uint32
}

// Valid reports whether h references a non-zero material slot ID.
func (h MaterialHandle) Valid() bool {
	return h.ID != 0
}

// MaterialBlendMode selects how a custom material's premultiplied RGBA output is composited.
type MaterialBlendMode uint8

const (
	// MaterialBlendPremul composites src + dst*(1 - src.a) (standard premultiplied alpha).
	MaterialBlendPremul MaterialBlendMode = iota
	// MaterialBlendOpaque writes src directly over dst without blending.
	MaterialBlendOpaque
	// MaterialBlendAdd adds src + dst (additive lighting/glow).
	MaterialBlendAdd
)

func (m MaterialBlendMode) String() string {
	switch m {
	case MaterialBlendPremul:
		return "premul"
	case MaterialBlendOpaque:
		return "opaque"
	case MaterialBlendAdd:
		return "add"
	default:
		return fmt.Sprintf("blend(%d)", m)
	}
}

// CustomFragInput carries per-pixel inputs passed to MaterialDesc.SoftwareFrag
// and mirrors the portable GPU shader ABI across Metal, Vulkan, and D3D11.
type CustomFragInput struct {
	UV         [2]float32                  // normalized [0,1] across primitive bounds
	LocalPx    [2]float32                  // pixel offset from primitive top-left
	SizePx     [2]float32                  // primitive size in physical pixels
	Color      [4]float32                  // premultiplied tint * layer opacity
	U0         [4]float32                  // inline uniform vec4 (prim.Extra)
	U1         [4]float32                  // secondary uniform vec4 (ParamEntry.Color)
	U2         [4]float32                  // tertiary uniform vec4 (ParamEntry.Scalars)
	SampleTex0 func(u, v float32) [4]float32 // samples bound Tex0 in premultiplied linear-sRGB RGBA (or zero)
	SampleTex1 func(u, v float32) [4]float32 // samples bound Tex1 in premultiplied linear-sRGB RGBA (or zero)
	SampleTex2 func(u, v float32) [4]float32 // samples bound Tex2 in premultiplied linear-sRGB RGBA (or zero)
	SampleTex3 func(u, v float32) [4]float32 // samples bound Tex3 in premultiplied linear-sRGB RGBA (or zero)
}

// MaterialDesc defines a cross-backend custom shader material.
//
// Each GPU backend uses its native shader representation (MSLSource or MTLLib
// on Metal, SPIRV on Vulkan, HLSLSource or DXBC on D3D11) and Software uses
// SoftwareFrag as the deterministic CPU fallback and parity oracle.
type MaterialDesc struct {
	Name            string
	EntryPoint      string // defaults to "etch_main"
	BlendMode       MaterialBlendMode
	ExpectsTextures int  // advisory count (0..4) for DevTools telemetry
	ReadsBackdrop   bool // samples the rendered backdrop as tex0 (MyGo backdropSample parity)

	// Metal (darwin): snippet defining
	//   `float4 etch_main(EtchFrag in, texture2d<float> tex0, texture2d<float> tex1, texture2d<float> tex2, texture2d<float> tex3, sampler samp)`
	// OR precompiled .metallib bytecode exporting EntryPoint with CustomOut stage_in.
	MSLSource string
	MTLLib    []byte

	// Vulkan (linux/darwin): SPIR-V fragment shader matching the 7-location
	// EtchFrag input ABI (uv, local_px, size_px, color, u0, u1, u2) +
	// set=1/binding=0..3 tex0..tex3.
	SPIRV []byte

	// D3D11 (windows): HLSL snippet defining
	//   `float4 etch_main(EtchFrag in)` (reading tex0, tex1, tex2, tex3, samp)
	// OR precompiled DXBC pixel shader bytecode.
	HLSLSource string
	DXBC       []byte

	// Software: deterministic Go per-pixel reference implementation.
	SoftwareFrag func(in CustomFragInput) [4]float32

	// OnRelease is invoked strictly after in-flight GPU frames referencing this
	// generation have retired (or on Delete/Close).
	OnRelease func()
}

// MaterialEntry is a thread-safe snapshot of a live MaterialRegistry slot.
type MaterialEntry struct {
	RegistryID uint64
	ID         uint16
	Gen        uint32
	Desc       MaterialDesc
}

// MaterialInfo is a lightweight, DevTools-friendly metadata summary of a Material.
type MaterialInfo struct {
	ID              uint16   `json:"id"`
	Gen             uint32   `json:"gen"`
	Name            string   `json:"name"`
	EntryPoint      string   `json:"entry_point"`
	BlendMode       string   `json:"blend_mode"`
	ExpectsTextures int      `json:"expects_textures,omitempty"`
	ReadsBackdrop   bool     `json:"reads_backdrop,omitempty"`
	Backends        []string `json:"backends,omitempty"`
}

// MaterialRegistrySnapshot captures DevTools metadata for all live Materials.
type MaterialRegistrySnapshot struct {
	Frame          uint64         `json:"frame"`
	WriteEpoch     uint64         `json:"write_epoch"`
	EvictEpoch     uint64         `json:"evict_epoch"`
	RetiredPending int            `json:"retired_pending"`
	Entries        []MaterialInfo `json:"entries,omitempty"`
}

type matSlot struct {
	id   uint16
	gen  uint32
	desc MaterialDesc
}

type retiredMatEntry struct {
	onRelease   func()
	retireFrame uint64
}

var nextMaterialRegistryID atomic.Uint64

// MaterialRegistry manages portable custom shader Materials by compact uint16
// IDs with generational handles and a 3-frame retire ring matching TextureRegistry.
type MaterialRegistry struct {
	mu         sync.RWMutex
	registryID uint64
	frame      atomic.Uint64
	writeEpoch atomic.Uint64
	evictEpoch atomic.Uint64
	nextID     uint16
	slots      map[uint16]*matSlot
	retired    []retiredMatEntry
	releaseBuf []func()
	closed     bool
}

// NewMaterialRegistry allocates an empty MaterialRegistry.
func NewMaterialRegistry() *MaterialRegistry {
	return &MaterialRegistry{
		registryID: nextMaterialRegistryID.Add(1),
		nextID:     1,
		slots:      make(map[uint16]*matSlot, 16),
	}
}

func (r *MaterialRegistry) allocIDLocked() (uint16, bool) {
	if len(r.slots) >= 65535 {
		return 0, false
	}
	id := r.nextID
	for range 65535 {
		if id == 0 {
			id = 1
		}
		if _, exists := r.slots[id]; !exists {
			next := id + 1
			if next == 0 {
				next = 1
			}
			r.nextID = next
			return id, true
		}
		id++
	}
	return 0, false
}

func cloneMaterialDesc(desc MaterialDesc) MaterialDesc {
	if len(desc.MTLLib) > 0 {
		b := make([]byte, len(desc.MTLLib))
		copy(b, desc.MTLLib)
		desc.MTLLib = b
	}
	if len(desc.SPIRV) > 0 {
		b := make([]byte, len(desc.SPIRV))
		copy(b, desc.SPIRV)
		desc.SPIRV = b
	}
	if len(desc.DXBC) > 0 {
		b := make([]byte, len(desc.DXBC))
		copy(b, desc.DXBC)
		desc.DXBC = b
	}
	if desc.EntryPoint == "" {
		desc.EntryPoint = "etch_main"
	}
	return desc
}

// Register allocates a new Material slot and attaches desc.
func (r *MaterialRegistry) Register(desc MaterialDesc) (MaterialHandle, bool) {
	if r == nil {
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return MaterialHandle{}, false
	}
	desc = cloneMaterialDesc(desc)
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return MaterialHandle{}, false
	}
	id, ok := r.allocIDLocked()
	if !ok {
		r.mu.Unlock()
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return MaterialHandle{}, false
	}
	r.slots[id] = &matSlot{
		id:   id,
		gen:  1,
		desc: desc,
	}
	r.writeEpoch.Add(1)
	r.mu.Unlock()
	return MaterialHandle{ID: id, Gen: 1}, true
}

// Update swaps the MaterialDesc on slot h, bumping its generation so backends
// recompile pipelines and retiring any previous generation's OnRelease hook
// after the 3-frame GPU retire window.
func (r *MaterialRegistry) Update(h MaterialHandle, desc MaterialDesc) (MaterialHandle, bool) {
	if r == nil || h.ID == 0 {
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return MaterialHandle{}, false
	}
	desc = cloneMaterialDesc(desc)
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return MaterialHandle{}, false
	}
	sl := r.slots[h.ID]
	if sl == nil {
		r.mu.Unlock()
		if desc.OnRelease != nil {
			desc.OnRelease()
		}
		return MaterialHandle{}, false
	}
	if sl.desc.OnRelease != nil {
		r.retired = append(r.retired, retiredMatEntry{
			onRelease:   sl.desc.OnRelease,
			retireFrame: r.frame.Load() + inFlightRetireFrames,
		})
	}
	sl.gen++
	if sl.gen == 0 {
		sl.gen = 1
	}
	sl.desc = desc
	out := MaterialHandle{ID: sl.id, Gen: sl.gen}
	r.writeEpoch.Add(1)
	r.mu.Unlock()
	return out, true
}

// Get returns a snapshot of the Material registered at id.
func (r *MaterialRegistry) Get(id uint16) (MaterialEntry, bool) {
	if r == nil || id == 0 {
		return MaterialEntry{}, false
	}
	r.mu.RLock()
	sl := r.slots[id]
	if sl == nil {
		r.mu.RUnlock()
		return MaterialEntry{}, false
	}
	entry := MaterialEntry{
		RegistryID: r.registryID,
		ID:         sl.id,
		Gen:        sl.gen,
		Desc:       sl.desc,
	}
	r.mu.RUnlock()
	return entry, true
}

// Delete removes Material slot id and queues its OnRelease hook in the retire ring.
func (r *MaterialRegistry) Delete(id uint16) bool {
	if r == nil || id == 0 {
		return false
	}
	r.mu.Lock()
	sl := r.slots[id]
	if sl == nil {
		r.mu.Unlock()
		return false
	}
	if sl.desc.OnRelease != nil {
		r.retired = append(r.retired, retiredMatEntry{
			onRelease:   sl.desc.OnRelease,
			retireFrame: r.frame.Load() + inFlightRetireFrames,
		})
	}
	delete(r.slots, id)
	r.evictEpoch.Add(1)
	r.mu.Unlock()
	return true
}

// DeleteHandle deletes h only if h is non-zero.
func (r *MaterialRegistry) DeleteHandle(h MaterialHandle) bool {
	return r.Delete(h.ID)
}

// AdvanceFrame advances the GPU frame counter and invokes retired OnRelease hooks.
func (r *MaterialRegistry) AdvanceFrame() uint64 {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	f := r.frame.Add(1)
	var ready []func()
	if len(r.retired) > 0 {
		kept := r.retired[:0]
		for i := range r.retired {
			if r.retired[i].retireFrame <= f {
				if r.retired[i].onRelease != nil {
					ready = append(ready, r.retired[i].onRelease)
				}
			} else {
				kept = append(kept, r.retired[i])
			}
		}
		clear(r.retired[len(kept):])
		r.retired = kept
	}
	r.mu.Unlock()

	for _, fn := range ready {
		fn()
	}
	return f
}

// FlushRetired immediately invokes all pending OnRelease hooks in the retire ring.
func (r *MaterialRegistry) FlushRetired() {
	if r == nil {
		return
	}
	r.mu.Lock()
	var ready []func()
	if len(r.retired) > 0 {
		ready = r.releaseBuf[:0]
		for i := range r.retired {
			if r.retired[i].onRelease != nil {
				ready = append(ready, r.retired[i].onRelease)
			}
		}
		r.releaseBuf = ready[:0]
		clear(r.retired)
		r.retired = r.retired[:0]
	}
	r.mu.Unlock()

	for _, fn := range ready {
		fn()
	}
}

// Close deletes all active Material slots and invokes all pending OnRelease hooks.
func (r *MaterialRegistry) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.closed = true
	var ready []func()
	for id, sl := range r.slots {
		if sl.desc.OnRelease != nil {
			ready = append(ready, sl.desc.OnRelease)
		}
		delete(r.slots, id)
	}
	for i := range r.retired {
		if r.retired[i].onRelease != nil {
			ready = append(ready, r.retired[i].onRelease)
		}
	}
	clear(r.retired)
	r.retired = nil
	r.evictEpoch.Add(1)
	r.mu.Unlock()

	for _, fn := range ready {
		fn()
	}
}

// Len returns the number of currently registered material slots.
func (r *MaterialRegistry) Len() int {
	if r == nil {
		return 0
	}
	r.mu.RLock()
	n := len(r.slots)
	r.mu.RUnlock()
	return n
}

// WriteEpoch returns the monotonically increasing write mutation counter.
func (r *MaterialRegistry) WriteEpoch() uint64 {
	if r == nil {
		return 0
	}
	return r.writeEpoch.Load()
}

// EvictEpoch returns the monotonically increasing slot deletion counter.
func (r *MaterialRegistry) EvictEpoch() uint64 {
	if r == nil {
		return 0
	}
	return r.evictEpoch.Load()
}

// Snapshot returns a deterministic metadata snapshot of all registered materials
// for DevTools inspection without blocking or copying heavy shader blobs.
func (r *MaterialRegistry) Snapshot() MaterialRegistrySnapshot {
	if r == nil {
		return MaterialRegistrySnapshot{}
	}
	r.mu.RLock()
	entries := make([]MaterialInfo, 0, len(r.slots))
	for _, sl := range r.slots {
		var backends []string
		if sl.desc.MSLSource != "" || len(sl.desc.MTLLib) > 0 {
			backends = append(backends, "metal")
		}
		if len(sl.desc.SPIRV) > 0 {
			backends = append(backends, "vulkan")
		}
		if sl.desc.HLSLSource != "" || len(sl.desc.DXBC) > 0 {
			backends = append(backends, "d3d11")
		}
		if sl.desc.SoftwareFrag != nil {
			backends = append(backends, "software")
		}
		name := sl.desc.Name
		if name == "" {
			name = fmt.Sprintf("material#%d", sl.id)
		}
		ep := sl.desc.EntryPoint
		if ep == "" {
			ep = "etch_main"
		}
		entries = append(entries, MaterialInfo{
			ID:              sl.id,
			Gen:             sl.gen,
			Name:            name,
			EntryPoint:      ep,
			BlendMode:       sl.desc.BlendMode.String(),
			ExpectsTextures: sl.desc.ExpectsTextures,
			ReadsBackdrop:   sl.desc.ReadsBackdrop,
			Backends:        backends,
		})
	}
	retiredPending := len(r.retired)
	r.mu.RUnlock()

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].ID < entries[j].ID
	})
	return MaterialRegistrySnapshot{
		Frame:          r.frame.Load(),
		WriteEpoch:     r.writeEpoch.Load(),
		EvictEpoch:     r.evictEpoch.Load(),
		RetiredPending: retiredPending,
		Entries:        entries,
	}
}

// CustomBackdropBoxPx computes the integer physical-pixel bounding box of p and
// layer scale factor for BackdropEffect / CustomMaterial backdrop capture.
func CustomBackdropBoxPx(p scene.Primitive, layer scene.LayerGPU, xforms3D []scene.Transform3DGPU, scale float32) (boxPx image.Rectangle, rScale float32, ok bool) {
	if p.Bounds[2] <= 0 || p.Bounds[3] <= 0 {
		return image.Rectangle{}, 1, false
	}
	if scale <= 0 {
		scale = 1
	}
	rScale = 1
	if layer.IsTransform3D() {
		idx := int(layer.Transform[0])
		if idx < 0 || idx >= len(xforms3D) {
			return image.Rectangle{}, 1, false
		}
		wb, projOK := scene.ProjectRect(xforms3D[idx].M, geom.RectF{
			X: float64(p.Bounds[0]),
			Y: float64(p.Bounds[1]),
			W: float64(p.Bounds[2]),
			H: float64(p.Bounds[3]),
		})
		if !projOK || wb.W <= 0 || wb.H <= 0 {
			return image.Rectangle{}, 1, false
		}
		boxPx = image.Rect(
			int(math.Floor(wb.X*float64(scale))),
			int(math.Floor(wb.Y*float64(scale))),
			int(math.Ceil((wb.X+wb.W)*float64(scale))),
			int(math.Ceil((wb.Y+wb.H)*float64(scale))),
		)
		return boxPx, rScale, !boxPx.Empty()
	}

	t := layer.Transform
	_, _, rScale = TransformScale(t)
	var minX, minY, maxX, maxY float32
	if scene.IsAxisAligned(t) {
		wx0 := (t[0]*p.Bounds[0] + t[4]) * scale
		wy0 := (t[3]*p.Bounds[1] + t[5]) * scale
		wx1 := (t[0]*(p.Bounds[0]+p.Bounds[2]) + t[4]) * scale
		wy1 := (t[3]*(p.Bounds[1]+p.Bounds[3]) + t[5]) * scale
		minX, maxX = min(wx0, wx1), max(wx0, wx1)
		minY, maxY = min(wy0, wy1), max(wy0, wy1)
	} else {
		lx0, ly0 := p.Bounds[0], p.Bounds[1]
		lx1, ly1 := p.Bounds[0]+p.Bounds[2], p.Bounds[1]+p.Bounds[3]
		x0 := t[0]*lx0 + t[2]*ly0 + t[4]
		y0 := t[1]*lx0 + t[3]*ly0 + t[5]
		x1 := t[0]*lx1 + t[2]*ly0 + t[4]
		y1 := t[1]*lx1 + t[3]*ly0 + t[5]
		x2 := t[0]*lx1 + t[2]*ly1 + t[4]
		y2 := t[1]*lx1 + t[3]*ly1 + t[5]
		x3 := t[0]*lx0 + t[2]*ly1 + t[4]
		y3 := t[1]*lx0 + t[3]*ly1 + t[5]
		minX = min(min(x0, x1), min(x2, x3)) * scale
		minY = min(min(y0, y1), min(y2, y3)) * scale
		maxX = max(max(x0, x1), max(x2, x3)) * scale
		maxY = max(max(y0, y1), max(y2, y3)) * scale
	}
	boxPx = image.Rect(
		int(math.Floor(float64(minX))),
		int(math.Floor(float64(minY))),
		int(math.Ceil(float64(maxX))),
		int(math.Ceil(float64(maxY))),
	)
	return boxPx, rScale, !boxPx.Empty()
}
