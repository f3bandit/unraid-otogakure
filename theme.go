// Otogakure: the Phosphor look. The web page takes the accent colour, background texture and fonts from the
// Phosphor theme installed on this Unraid server (its own settings), so it matches the Unraid pages and follows
// changes to them. Without Phosphor it keeps Phosphor's default look (amber, no texture).
// Copyright (C) 2026 f3bandit. MIT License.

package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	phosphorCfg = "/boot/config/plugins/phosphor.theme/phosphor.theme.cfg"
	phosphorDir = "/usr/local/emhttp/plugins/phosphor.theme"
)

var phosphorAccents = map[string]string{"amber": "#ffb347", "red": "#ff6b5e", "green": "#5cf08a", "blue": "#6cb6ff", "purple": "#c792ff"}

type look struct{ Accent, Texture string } // texture "" when none

func phosphorLook() look {
	l := look{Accent: "amber"}
	if _, err := os.Stat(phosphorCfg); err != nil {
		return l
	}
	cfg := map[string]string{}
	readKV(phosphorCfg, cfg)
	if cfg["ENABLED"] == "no" {
		return l
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(phosphorCfg), "DISABLE")); err == nil {
		return l
	}
	if _, ok := phosphorAccents[cfg["ACCENT"]]; ok {
		l.Accent = cfg["ACCENT"]
	}
	tex := cfg["TEXTURE"]
	if tex == "" {
		tex = "hex"
	}
	if tex != "none" {
		if _, err := os.Stat(texFile(l.Accent, tex)); err == nil {
			l.Texture = tex
		}
	}
	return l
}

func texFile(accent, tex string) string {
	return filepath.Join(phosphorDir, "images", "tex-"+accent+"-"+tex+".svg")
}

// themeCSS: the accent colour, texture and fonts as CSS for the web pages.
func themeCSS(w http.ResponseWriter, r *http.Request) {
	l := phosphorLook()
	w.Header().Set("Content-Type", "text/css")
	w.Header().Set("Cache-Control", "no-cache")
	fmt.Fprintf(w, ":root{--acc:%s;--tex:%s}\n", phosphorAccents[l.Accent], map[bool]string{true: "url(/theme/tex.svg)", false: "none"}[l.Texture != ""])
	for _, f := range []struct{ file, family, weight string }{
		{"inter-Regular.woff2", "Phosphor Inter", "400"}, {"inter-Medium.woff2", "Phosphor Inter", "500"},
		{"inter-SemiBold.woff2", "Phosphor Inter", "600 700"}, {"dejavu-sans-mono.woff2", "Phosphor Mono", "400"},
	} {
		if _, err := os.Stat(filepath.Join(phosphorDir, "fonts", f.file)); err == nil {
			fmt.Fprintf(w, "@font-face{font-family:%q;src:url(/theme/%s) format(\"woff2\");font-weight:%s;font-display:swap}\n", f.family, f.file, f.weight)
		}
	}
}

// themeFile serves the texture and fonts from the Phosphor theme.
func themeFile(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/theme/")
	switch {
	case name == "tex.svg":
		l := phosphorLook()
		if l.Texture == "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, texFile(l.Accent, l.Texture))
	case strings.HasSuffix(name, ".woff2") && !strings.ContainsAny(name, "/\\"):
		w.Header().Set("Cache-Control", "max-age=86400")
		http.ServeFile(w, r, filepath.Join(phosphorDir, "fonts", name))
	default:
		http.NotFound(w, r)
	}
}

// themedIcon: the app icon with its sound wave in the theme's accent colour.
func themedIcon() string {
	return strings.ReplaceAll(iconSVG, "#ffb347", phosphorAccents[phosphorLook().Accent])
}
