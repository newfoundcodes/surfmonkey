package hostcheck

import (
	"context"
	"fmt"
	"strings"
)

// fontCoverage records which scripts the installed fonts cover.
type fontCoverage struct {
	zh, ja, ko bool
	cjkFont    string
	emojiFont  string
	count      int
}

// fileFonts maps substrings of font file names to the scripts they cover. It
// is used when fontconfig's fc-list is not installed, as in minimal images.
var fileFonts = []struct {
	marker         string
	zh, ja, ko, em bool
}{
	{"cjk", true, true, true, false},
	{"sourcehan", true, true, true, false},
	{"notosanssc", true, false, false, false},
	{"notoserifsc", true, false, false, false},
	{"notosansjp", false, true, false, false},
	{"notoserifjp", false, true, false, false},
	{"notosanskr", false, false, true, false},
	{"notoserifkr", false, false, true, false},
	{"wqy", true, false, false, false},
	{"wenquanyi", true, false, false, false},
	{"droidsansfallback", true, false, false, false},
	{"uming", true, false, false, false},
	{"ukai", true, false, false, false},
	{"ipag", false, true, false, false},
	{"ipamincho", false, true, false, false},
	{"ipaex", false, true, false, false},
	{"takao", false, true, false, false},
	{"vlgothic", false, true, false, false},
	{"nanum", false, false, true, false},
	{"baekmuk", false, false, true, false},
	{"emoji", false, false, false, true},
}

// cover adds the scripts one font supports.
func (f *fontCoverage) cover(name string, zh, ja, ko bool) {
	f.zh, f.ja, f.ko = f.zh || zh, f.ja || ja, f.ko || ko
	if (zh || ja || ko) && f.cjkFont == "" {
		f.cjkFont = name
	}
}

// fromFontconfig reads the output of `fc-list : family lang`.
func (f *fontCoverage) fromFontconfig(out string) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		families, langs, _ := strings.Cut(line, ":lang=")
		name, _, _ := strings.Cut(families, ",")
		name = strings.TrimSpace(name)
		f.count++
		var zh, ja, ko bool
		for _, l := range strings.Split(langs, "|") {
			switch {
			case l == "ja":
				ja = true
			case l == "ko":
				ko = true
			case strings.HasPrefix(l, "zh"):
				zh = true
			}
		}
		f.cover(name, zh, ja, ko)
		if f.emojiFont == "" && strings.Contains(strings.ToLower(families), "emoji") {
			f.emojiFont = name
		}
	}
}

// fromFiles guesses the coverage from font file names.
func (f *fontCoverage) fromFiles(files []string) {
	for _, file := range files {
		name := strings.ToLower(file)
		f.count++
		squeezed := strings.NewReplacer("-", "", "_", "", " ", "").Replace(name)
		for _, m := range fileFonts {
			if !strings.Contains(squeezed, m.marker) {
				continue
			}
			f.cover(file, m.zh, m.ja, m.ko)
			if m.em && f.emojiFont == "" {
				f.emojiFont = file
			}
		}
	}
}

// fonts checks that Chinese, Japanese, Korean and emoji characters have a
// font to render with; without one they come out as empty boxes.
func (c *checker) fonts(ctx context.Context) []Result {
	if !c.linux() {
		return nil
	}
	var cov fontCoverage
	switch out, ok := c.fcList(ctx); {
	case ok:
		cov.fromFontconfig(out)
	case c.env.FontFiles != nil:
		cov.fromFiles(c.env.FontFiles())
	default:
		return nil
	}
	if cov.count == 0 {
		return []Result{{Name: "fonts", Status: Warn, Detail: "no fonts are installed; pages render without text", Fix: c.fontFix(true, true, true)}}
	}
	var missing []string
	for _, s := range []struct {
		have bool
		name string
	}{{cov.zh, "Chinese"}, {cov.ja, "Japanese"}, {cov.ko, "Korean"}} {
		if !s.have {
			missing = append(missing, s.name)
		}
	}
	needEmoji := cov.emojiFont == ""
	if needEmoji {
		missing = append(missing, "emoji")
	}
	if len(missing) == 0 {
		return []Result{{Name: "fonts", Status: OK, Detail: fmt.Sprintf("%d fonts, with Chinese, Japanese and Korean (%s) and emoji (%s)", cov.count, cov.cjkFont, cov.emojiFont)}}
	}
	return []Result{{Name: "fonts", Status: Warn, Fix: c.fontFix(len(missing) > btoi(needEmoji), needEmoji, false),
		Detail: fmt.Sprintf("%d fonts, but none for %s; those characters render as empty boxes in screenshots and PDFs", cov.count, joinAnd(missing))}}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// joinAnd joins words as "a, b and c".
func joinAnd(words []string) string {
	switch len(words) {
	case 0:
		return ""
	case 1:
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

// fcList asks fontconfig for the installed families and the languages they cover.
func (c *checker) fcList(ctx context.Context) (string, bool) {
	if c.env.Run == nil || c.env.LookPath == nil {
		return "", false
	}
	if _, err := c.env.LookPath("fc-list"); err != nil {
		return "", false
	}
	out, err := c.env.Run(ctx, "fc-list", ":", "family", "lang")
	if err != nil {
		return "", false
	}
	return out, true
}

// fontFix is the command that installs the missing fonts on this distribution.
func (c *checker) fontFix(cjk, emoji, base bool) string {
	var pkgs []string
	var install, update string
	switch c.distro().family {
	case "debian":
		update, install = "apt-get update", "apt-get install -y --no-install-recommends "
		if base {
			pkgs = append(pkgs, "fonts-liberation", "fonts-dejavu-core")
		}
		if cjk {
			pkgs = append(pkgs, "fonts-noto-cjk")
		}
		if emoji {
			pkgs = append(pkgs, "fonts-noto-color-emoji")
		}
	case "alpine":
		install = "apk add --no-cache "
		if base {
			pkgs = append(pkgs, "ttf-dejavu", "ttf-liberation")
		}
		if cjk {
			pkgs = append(pkgs, "font-noto-cjk")
		}
		if emoji {
			pkgs = append(pkgs, "font-noto-emoji")
		}
	case "fedora", "rhel":
		install = "dnf install -y "
		cjkPkg, emojiPkg := "google-noto-sans-cjk-fonts", "google-noto-color-emoji-fonts"
		if c.distro().family == "rhel" {
			cjkPkg, emojiPkg = "google-noto-sans-cjk-ttc-fonts", "google-noto-emoji-color-fonts"
		}
		if base {
			pkgs = append(pkgs, "liberation-fonts", "dejavu-sans-fonts")
		}
		if cjk {
			pkgs = append(pkgs, cjkPkg)
		}
		if emoji {
			pkgs = append(pkgs, emojiPkg)
		}
	case "arch":
		install = "pacman -S --needed --noconfirm "
		if base {
			pkgs = append(pkgs, "ttf-dejavu", "ttf-liberation")
		}
		if cjk {
			pkgs = append(pkgs, "noto-fonts-cjk")
		}
		if emoji {
			pkgs = append(pkgs, "noto-fonts-emoji")
		}
	default:
		return "install fonts for the missing scripts with your package manager (Noto CJK, Noto Color Emoji), or copy their .ttf and .otf files into /usr/local/share/fonts and run `fc-cache -f`"
	}
	cmd := c.sudo() + install + strings.Join(pkgs, " ")
	if update != "" && c.container() != "" {
		cmd = c.sudo() + update + " && " + cmd
	}
	return cmd
}
