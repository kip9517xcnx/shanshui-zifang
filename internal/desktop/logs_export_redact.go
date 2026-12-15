package desktop

import (
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const exportWindowsRoot = `(?:[A-Za-z]:[\\/]+|\\\\[?.]\\[A-Za-z]:[\\/]+|\\\\|//)`

var (
	exportSSHFingerprintPattern = `SHA256:[A-Za-z0-9+/]{43}`
	exportURLPattern            = `[A-Za-z][A-Za-z0-9+.-]*://[^\s"'<>]+`
	exportPathPattern           = `"` + exportWindowsRoot + `[^"\r\n]*"|'` + exportWindowsRoot + `[^'\r\n]*'|` + exportWindowsRoot + `[^\r\n:"'<>|,;]*`
	exportIPPattern             = `(?:[0-9]{1,3}\.){3}[0-9]{1,3}|\[[0-9A-Fa-f:.]+(?:%[A-Za-z0-9_.-]+)?\]|(?:[0-9A-Fa-f.]*:){2,}[0-9A-Fa-f:.]*(?:%[A-Za-z0-9_.-]+)?`
	exportHostPattern           = `(?:[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?\.)+[A-Za-z][A-Za-z0-9-]{1,62}\.?`
	exportNextFieldPattern      = regexp.MustCompile(`\s+[A-Za-z][A-Za-z0-9_-]*=`)
	exportVersionContextPattern = regexp.MustCompile(`(?i)(?:version|runtime|tor|browser)[=: ]+$`)
)

// exportLogRedactor keeps aliases within one export. It covers configured
// identities and common address/path formats. Freeform details need review.
type exportLogRedactor struct {
	aliases map[string]string
	counts  map[string]int
}

func (r *exportLogRedactor) token(kind, value string) string {
	key := strings.ToLower(strings.TrimSpace(value))
	if kind == "ssh-key" {
		key = strings.TrimSpace(value)
	}
	if kind == "path" {
		key = strings.ReplaceAll(key, `\`, "/")
		for strings.Contains(key, "//") {
			key = strings.ReplaceAll(key, "//", "/")
		}
	}
	if token, ok := r.aliases[key]; ok {
		return token
	}
	r.counts[kind]++
	token := fmt.Sprintf("[%s-%d]", kind, r.counts[kind])
	r.aliases[key] = token
	return token
}

func (r *exportLogRedactor) identity(kind string, values ...string) {
	var token string
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			if token == "" {
				token = r.token(kind, value)
			}
			key := strings.ToLower(value)
			if _, exists := r.aliases[key]; !exists {
				r.aliases[key] = token
			}
		}
	}
}

func (r *exportLogRedactor) host(value string) string {
	if strings.TrimSpace(value) == "" {
		return ""
	}
	value = strings.TrimSuffix(strings.Trim(value, "[]"), ".")
	if address, err := netip.ParseAddr(value); err == nil {
		value = address.Unmap().String()
	}
	return r.token("host", value)
}

func (d *desktopApp) redactExportLogText(text string) string {
	redactor := &exportLogRedactor{aliases: map[string]string{}, counts: map[string]int{}}
	d.mu.Lock()
	store := d.store
	d.mu.Unlock()
	if store != nil {
		for _, server := range store.Servers() {
			redactor.identity("server", server.ID, server.Name, server.LegacyTunnelID)
			redactor.host(server.Host)
			redactor.identity("user", server.User)
			redactor.identity("path", server.KeyPath)
		}
		for _, proxy := range store.Proxies() {
			redactor.identity("proxy", proxy.ID, proxy.Name, proxy.LegacySavedID)
			redactor.host(proxy.Host)
			redactor.identity("user", proxy.Username)
		}
		for _, route := range store.Routes() {
			redactor.identity("route", route.ID, route.Name, route.LegacyTunnelID)
		}
		for _, browser := range store.Browsers() {
			redactor.identity("browser", browser.ID, browser.Name, browser.LegacyTunnelID)
		}
		for _, forward := range store.ForwardRules() {
			redactor.identity("forward", forward.ID, forward.Name, forward.LegacyTunnelID)
			redactor.host(forward.RemoteHost)
		}
		for _, site := range store.Sites() {
			redactor.identity("site", site.ID, site.Name)
			for _, host := range site.AllowHosts {
				redactor.host(host)
			}
		}
		redactor.identity("path", store.Path())
	}
	for _, path := range []string{d.logPath, d.browserDataDir, d.torDirectory, d.torStateRoot} {
		redactor.identity("path", path)
	}
	if d.logPath != "" {
		redactor.identity("path", filepath.Dir(d.logPath))
		redactor.identity("path", filepath.Dir(filepath.Dir(d.logPath)))
	}
	if executable, err := os.Executable(); err == nil {
		redactor.identity("path", executable)
		redactor.identity("path", filepath.Dir(executable))
	}
	if home, err := os.UserHomeDir(); err == nil {
		redactor.identity("path", home)
	}
	return redactor.redact(redactLogText(text))
}

func (r *exportLogRedactor) redact(text string) string {
	known := make([]string, 0, len(r.aliases))
	for value := range r.aliases {
		if value != "" {
			known = append(known, value)
		}
	}
	sort.Slice(known, func(i, j int) bool {
		if len(known[i]) == len(known[j]) {
			return known[i] < known[j]
		}
		return len(known[i]) > len(known[j])
	})
	for index := range known {
		known[index] = regexp.QuoteMeta(known[index])
	}
	pattern := "(" + exportURLPattern + ")|(" + exportPathPattern + ")|(" + exportIPPattern + ")|(" + exportHostPattern + ")|(" + exportSSHFingerprintPattern + ")"
	var knownAtStart *regexp.Regexp
	if len(known) > 0 {
		aliases := "(?i:" + strings.Join(known, "|") + ")"
		pattern += "|(" + aliases + ")"
		knownAtStart = regexp.MustCompile("^" + aliases)
	}
	matcher := regexp.MustCompile(pattern)
	var result strings.Builder
	last := 0
	for last < len(text) {
		match := matcher.FindStringSubmatchIndex(text[last:])
		if match == nil {
			break
		}
		for index := range match {
			if match[index] >= 0 {
				match[index] += last
			}
		}
		start, end := match[0], match[1]
		value := text[start:end]
		knownEnd := 0
		if knownAtStart != nil {
			if candidate := knownAtStart.FindStringIndex(text[start:]); candidate != nil {
				knownEnd = start + candidate[1]
			}
		}
		replacement := value
		switch {
		case knownEnd >= end && exportTokenBoundary(text, start, knownEnd):
			end = knownEnd
			replacement = r.aliases[strings.ToLower(text[start:end])]
		case match[2] >= 0:
			replacement = r.url(value)
		case match[4] >= 0:
			var consumed int
			replacement, consumed = r.path(value)
			end = start + consumed
		case match[10] >= 0 && exportTokenBoundary(text, start, end):
			replacement = r.token("ssh-key", value)
		case exportTokenBoundary(text, start, end):
			if token, ok := r.aliases[strings.ToLower(value)]; ok {
				replacement = token
			} else if address, err := netip.ParseAddr(strings.Trim(value, "[]")); err == nil {
				if !address.Is4() || !exportVersionContextPattern.MatchString(text[max(0, start-32):start]) {
					replacement = r.host(value)
				}
			} else if match[8] >= 0 && exportLooksLikeHost(value) {
				replacement = r.host(value)
			}
		}
		result.WriteString(text[last:start])
		result.WriteString(replacement)
		last = end
	}
	result.WriteString(text[last:])
	return result.String()
}

func exportTokenBoundary(text string, start, end int) bool {
	isWord := func(value rune) bool {
		return unicode.IsLetter(value) || unicode.IsDigit(value) || strings.ContainsRune("_-.", value)
	}
	if start > 0 {
		previous, _ := utf8.DecodeLastRuneInString(text[:start])
		if isWord(previous) {
			return false
		}
	}
	if end < len(text) {
		next, _ := utf8.DecodeRuneInString(text[end:])
		if isWord(next) {
			return false
		}
	}
	return true
}

func exportLooksLikeHost(value string) bool {
	extension := strings.TrimSuffix(value, ".")
	extension = extension[strings.LastIndex(extension, ".")+1:]
	switch strings.ToLower(extension) {
	case "exe", "dll", "log", "json", "txt", "md", "go", "tsx", "ts", "js", "css", "dpapi", "pem", "key", "zip", "bundle", "syso":
		return false
	}
	// Preserve Go error types such as net.OpError in diagnostic messages.
	return extension == strings.ToLower(extension) || extension == strings.ToUpper(extension)
}

func (r *exportLogRedactor) path(value string) (string, int) {
	consumed := len(value)
	if (strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`)) || (strings.HasPrefix(value, "'") && strings.HasSuffix(value, "'")) {
		quote := value[:1]
		return quote + r.token("path", value[1:len(value)-1]) + quote, consumed
	}
	if field := exportNextFieldPattern.FindStringIndex(value); field != nil {
		value = value[:field[0]]
	}
	value = strings.TrimRight(value, " \t")
	return r.token("path", value), len(value)
}

func (r *exportLogRedactor) url(value string) string {
	trimmed := strings.TrimRight(value, ").,;")
	suffix := value[len(trimmed):]
	authorityStart := strings.Index(trimmed, "://") + 3
	authorityEnd := len(trimmed)
	if offset := strings.IndexAny(trimmed[authorityStart:], "/?#"); offset >= 0 {
		authorityEnd = authorityStart + offset
	}
	if offset := strings.LastIndex(trimmed[authorityStart:authorityEnd], "@"); offset >= 0 {
		trimmed = trimmed[:authorityStart] + trimmed[authorityStart+offset+1:]
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Hostname() == "" && parsed.Scheme != "file") {
		return r.token("url", trimmed) + suffix
	}
	if parsed.Scheme == "file" {
		return "file://" + r.token("path", parsed.Host+parsed.Path) + suffix
	}
	result := parsed.Scheme + "://" + r.host(parsed.Hostname())
	if port := parsed.Port(); port != "" {
		result += ":" + port
	}
	if parsed.Path != "" && parsed.Path != "/" {
		result += "/" + r.token("url-path", parsed.Path)
	}
	return result + suffix
}
