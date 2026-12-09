package devtools

import (
	"fmt"

	"github.com/ekesti/etch/kit/icon"
	"github.com/ekesti/etch/kit/pane"
	"github.com/ekesti/etch/ui"
)

func init() {
	renderVaultTab = renderVaultTabImpl
}

func renderVaultTabImpl(c *ui.Ctx, st *Store) {
	scrollSt := ui.UseScrollState(c)
	_ = st.Rev.Get(c)

	st.mu.RLock()
	keys := append([]string(nil), st.VaultKeys...)
	totalBytes := st.VaultBytes
	st.mu.RUnlock()

	pane.ScrollArea(c, scrollSt, func(c *ui.Ctx) {
		ui.Col(c).W(ui.Fill).H(ui.Hug).PadAll(10).Gap(10).Body(func() {
			ui.Row(c).W(ui.Fill).H(ui.Hug).Gap(6).Body(func() {
				DevMetricCell(c, "VAULT KEYS", fmt.Sprintf("%d", len(keys)), ColBlue)
				DevMetricCell(c, "RETAINED BYTES", fmt.Sprintf("%d B", totalBytes), ColEmerald)
				DevMetricCell(c, "PERSISTENCE", "Host Process A", ColIce)
			})

			DevCard(c, "SESSION STATE VAULT", icon.Database, true, func() {
				ToolbarGroup(c, func() {
					DevButton(c, "Refresh", BtnSecondary, DevButtonOpts{
						Icon:      icon.Refresh,
						HasIcon:   true,
						Compact:   true,
						TestID:    "devtools-vault-refresh-btn",
						AriaLabel: "Refresh Vault Keys",
					}, func() {
						st.RefreshMask(RefreshMaskVault)
					})
					DevButton(c, "Clear Vault", BtnDanger, DevButtonOpts{
						Icon:      icon.Trash,
						HasIcon:   true,
						Compact:   true,
						Disabled:  len(keys) == 0,
						TestID:    "devtools-vault-clear-btn",
						AriaLabel: "Clear All State Vault Keys",
					}, func() {
						st.ClearVault()
					})
				})
			}, func() {
				ui.Text(c, "Process A retains serialized ui.StateVault keys across Process B hot-reloads in dev --live mode.", StyleBody()).Fg(ColTextMuted)
				HairlineH(c)
				if len(keys) == 0 {
					ui.Text(c, "No persistent State Vault keys stored yet.", StyleMuted()).Fg(ColTextDim)
					return
				}
				for i, k := range keys {
					key := k
					ui.Key(c, i, func() {
						ui.Row(c).W(ui.Fill).H(ui.Px(22)).PadXY(6, 0).Gap(6).Radius(4).Bg(ColWell).Cross(ui.AlignCenter).Body(func() {
							Chip(c, fmt.Sprintf("#%d", i+1), ColBlue, ColHaloSurface)
							ui.Text(c, key, StyleMonoSmall()).Fg(ColTextStrong).Ellipsis()
						})
					})
				}
			})
		})
	}).Fill()
}
