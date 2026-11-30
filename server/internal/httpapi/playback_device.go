package httpapi

import (
	"strings"
	"unicode"

	"croon/server/internal/catalog"
)

func playbackDevice(platform, name, clientType, userAgent string) catalog.PlaybackDevice {
	platform = strings.TrimSpace(platform)
	switch platform {
	case "iPhone", "iPad", "iOS", "Windows", "Mac", "Android", "Linux", "HarmonyOS", "Web":
	default:
		ua := strings.ToLower(userAgent)
		switch {
		case strings.Contains(ua, "iphone"):
			platform = "iPhone"
		case strings.Contains(ua, "ipad"):
			platform = "iPad"
		case strings.Contains(ua, "android"):
			platform = "Android"
		case strings.Contains(ua, "windows"):
			platform = "Windows"
		case strings.Contains(ua, "macintosh") || strings.Contains(ua, "mac os"):
			platform = "Mac"
		case strings.Contains(ua, "linux"):
			platform = "Linux"
		case strings.Contains(ua, "mozilla/"):
			platform = "Web"
		default:
			platform = ""
		}
	}
	name = strings.Join(strings.FieldsFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Cf, r)
	}), " ")
	runes := []rune(name)
	if len(runes) > 80 {
		name = strings.TrimSpace(string(runes[:80]))
	}
	clientType = strings.ToLower(strings.TrimSpace(clientType))
	switch clientType {
	case "croon", "vscode", "jetbrains":
	default:
		clientType = ""
	}
	if strings.EqualFold(name, "VS Code") && (clientType == "" || clientType == "vscode") {
		clientType, name = "vscode", ""
	}
	return catalog.PlaybackDevice{Platform: platform, Name: name, ClientType: clientType}
}
