// Package scene implements Etch's Tier 2 low-level L0 retained GPU scene graph,
// parameter table, curve/brush tables, and frame plan compiler.
//
// # Stability Tier (v1 SPI Boundary)
//
// Package scene is a low-level engine SPI consumed primarily by rt/*, ui, and
// internal/gpu backends rather than everyday application code:
//   - Stable entry points: Scene, AllocChunk/UpdateChunk/FreeChunk, LayerTable,
//     ParamTable, BrushTable, CurveBuilder/CurveTable, LayerDesc, and typed
//     Primitive constructors.
//   - Renderer-coupled SPI details: GPU-packed host-layout structs (*GPU such as
//     Primitive, LayerGPU, ClipNodeGPU, BrushGPU, GradientStopGPU, CurveSegGPU,
//     CurveBandGPU, CurveShapeGPU, Transform3DGPU) and shader bitflags reflect the
//     active backend buffer ABI and may evolve cleanly with renderer revisions.
package scene
