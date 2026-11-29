package panel

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
)

// Only offer to remove domains added to existing presets in 2.3.6.
// Keep new groups in saved state, where they may contain user edits.
var catalog236Additions = map[string]string{
	"bbc":       "ve-dash-uk-live.akamaized.net ve-uhd-push-uk-live.akamaized.net vod-sub-uk-live.akamaized.net vs-cmaf-push-uk-live.akamaized.net vs-cmaf-pushb-ww-live.akamaized.net vs-hls-push-uk-live.akamaized.net vs-hls-pushb-uk-live.akamaized.net",
	"chatgpt":   "chatgpt.site humb.apple.com ct.sendgrid.net openaicom-api-bdcpf8c6d2e9atf6.z01.azurefd.net openaicomproductionae4b.blob.core.windows.net",
	"claude":    "claude.site claudepages.dev",
	"discord":   "discord.dev discordpartygames.com",
	"rutracker": "maintracker.org",
	"spotify":   "spotify.map.fastlylb.net spotify.com.edgesuite.net",
	"telegram":  "comments.app quiz.directory tg.dev",
	"tiktok":    "tiktokstaticb.com tiktokvapp.com ttcdn-us.com tiktokv.com.edgesuite.net p16-tiktokcdn-com.akamaized.net",
	"youtube":   "withyoutube.com ggpht.cn",
}

func catalogRollback(st State) []CatalogUpdate {
	var out []CatalogUpdate
	for _, specs := range [][]Group{presets, additionalPresets} {
		for _, spec := range specs {
			added, ok := catalog236Additions[spec.ID]
			if !ok {
				continue
			}
			group, ok := catalogGroup(st.Groups, spec)
			if !ok {
				continue
			}
			var remove []string
			for _, domain := range strings.Fields(added) {
				if slices.Contains(group.Domains, domain) {
					remove = append(remove, domain)
				}
			}
			if len(remove) == 0 || len(remove) == len(group.Domains) {
				continue
			}
			id := "rollback-236-" + spec.ID
			sum := sha256.Sum256([]byte(group.ID + "\n" + strings.Join(remove, "\n")))
			out = append(out, CatalogUpdate{
				ID: id, Digest: hex.EncodeToString(sum[:]), Group: group,
				Missing: []string{}, Remove: remove,
			})
		}
	}
	return out
}

// Prefer an exact ID, then match the preset's primary host in a custom group.
func catalogGroup(groups []Group, spec Group) (Group, bool) {
	for _, group := range groups {
		if group.ID == spec.ID {
			return group, true
		}
	}
	for _, group := range groups {
		if slices.Contains(group.Domains, spec.Domains[0]) {
			return group, true
		}
	}
	return Group{}, false
}
