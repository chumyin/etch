package devtools

import (
	"fmt"
	"strings"

	"github.com/ekesti/etch/internal/devhost/icon"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/ui"
)

func init() {
	renderVaultTab = renderVaultTabImpl
}

func renderVaultTabImpl(c *ui.Ctx, st *Store) {
	scrollSt := ui.UseScrollState(c)
	confirmClear := ui.UseState(c, false)
	confirming := confirmClear.Get(c)
	_ = st.Rev.Get(c)

	st.mu.RLock()
	keys := append([]string(nil), st.VaultKeys...)
	totalBytes := st.VaultBytes
	tokens := st.Tokens
	st.mu.RUnlock()

	pane.ScrollArea(c, scrollSt, func(c *ui.Ctx) {
		ui.Col(c).W(ui.Fill).H(ui.Hug).Bg(ColWell).PadAll(10).Gap(10).Body(func() {
			ui.Row(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
				DevMetricCell(c, "VAULT KEYS", fmt.Sprintf("%d", len(keys)), ColBlue)
				DevMetricCell(c, "RETAINED BYTES", fmt.Sprintf("%d B", totalBytes), ColEmerald)
				DevMetricCell(c, "DESIGN TOKENS", fmt.Sprintf("%d", len(tokens.Colors)+len(tokens.Floats)), ColIce)
			})

			DevCard(c, fmt.Sprintf("SESSION STATE VAULT (%d)", len(keys)), icon.Database, true, func() {
				ToolbarGroup(c, func() {
					DevButton(c, "Refresh", BtnQuiet, DevButtonOpts{
						Icon:      icon.Refresh,
						HasIcon:   true,
						Compact:   true,
						TestID:    "devtools-vault-refresh-btn",
						AriaLabel: "Refresh Vault Keys",
					}, func() {
						_ = st.RefreshVault()
					})
					if confirming {
						DevButton(c, "Confirm", BtnDanger, DevButtonOpts{
							Compact:   true,
							TestID:    "devtools-vault-clear-confirm",
							AriaLabel: "Confirm clear StateVault",
						}, func() {
							confirmClear.Set(false)
							st.ClearVault()
						})
						DevButton(c, "Cancel", BtnSecondary, DevButtonOpts{
							Compact:   true,
							TestID:    "devtools-vault-clear-cancel",
							AriaLabel: "Cancel clear StateVault",
						}, func() {
							confirmClear.Set(false)
						})
					} else {
						DevButton(c, "Clear", BtnDanger, DevButtonOpts{
							Icon:      icon.Trash,
							HasIcon:   true,
							Compact:   true,
							Disabled:  len(keys) == 0,
							TestID:    "devtools-vault-clear-btn",
							AriaLabel: "Clear All State Vault Keys",
						}, func() {
							confirmClear.Set(true)
						})
					}
				})
			}, func() {
				ui.Text(c, "Process A retains serialized ui.StateVault entries across Process B hot-reloads in dev --live mode.", StyleBody()).Fg(ColTextMuted)
				HairlineH(c)
				if len(keys) == 0 {
					ui.Text(c, "No persistent State Vault keys stored yet.", StyleMuted()).Fg(ColTextDim)
					return
				}
				ui.Wrap(c).W(ui.Fill).Gap(6).Body(func() {
					for i, k := range keys {
						ns := "vault"
						rest := k
						if dot := strings.IndexByte(k, '.'); dot > 0 {
							ns = k[:dot]
							rest = k[dot+1:]
						}
						ui.Key(c, i, func() {
							ui.Row(c).H(ui.Px(24)).Pad(ui.PadTRBL(0, 7, 0, 5)).Gap(6).Radius(CtrlRadius).Bg(ColWell).Border(ui.Stroke(1, ColHairline)).Cross(ui.AlignCenter).Body(func() {
								Chip(c, ns, ColIce, ColIceFill)
								ui.Text(c, rest, StyleMonoSmall()).Fg(ColTextStrong).NoWrap()
							})
						})
					}
				})
			})

			if len(tokens.Colors) > 0 || len(tokens.Floats) > 0 {
				DevCard(c, fmt.Sprintf("REGISTERED DESIGN TOKENS (%d)", len(tokens.Colors)+len(tokens.Floats)), icon.Sliders, true, nil, func() {
					ui.Wrap(c).W(ui.Fill).Gap(6).Body(func() {
						for i, cname := range tokens.Colors {
							cName := cname
							ui.Key(c, "c-"+cName, func() {
								_ = i
								Chip(c, "◆ "+cName, ColIce, ColIceFill)
							})
						}
						for _, fname := range tokens.Floats {
							fName := fname
							ui.Key(c, "f-"+fName, func() {
								Chip(c, fName, ColViolet, ColVioletFill)
							})
						}
					})
				})
			}
		})
	}, pane.ScrollAreaOpts{
		Axes:          ui.ScrollVertical,
		ScrollbarSize: 7,
		Label:         "Session state vault",
		TestID:        "devtools-vault-scroll",
		RenderVBar:    devScrollVBar,
	}).W(ui.Fill).H(ui.Flex(1)).MinH(ui.Px(0))
}
