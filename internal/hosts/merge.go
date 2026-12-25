package hosts

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"strings"
	"unicode"

	"hosts-configure/internal/model"
)

const (
	// StartMarker begins the managed block inside a target hosts file.
	StartMarker = "# >>> hosts-configure managed start (DO NOT EDIT) >>>"
	// EndMarker ends the managed block inside a target hosts file.
	EndMarker = "# <<< hosts-configure managed end <<<"
)

// ValidateEntry validates an IP and one or more space-separated hostnames.
func ValidateEntry(ip, hostnames string) error {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return fmt.Errorf("IP 地址不能为空")
	}
	if _, err := netip.ParseAddr(ip); err != nil {
		return fmt.Errorf("无效的 IP 地址 %q: %w", ip, err)
	}

	fields := strings.Fields(hostnames)
	if len(fields) == 0 {
		return fmt.Errorf("主机名不能为空")
	}
	for _, h := range fields {
		if !isValidHostname(h) {
			return fmt.Errorf("无效的主机名 %q", h)
		}
	}
	return nil
}

func isValidHostname(h string) bool {
	if len(h) == 0 || len(h) > 253 {
		return false
	}
	for _, r := range h {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '.' || r == '_' {
			continue
		}
		return false
	}
	if strings.HasPrefix(h, ".") || strings.HasSuffix(h, ".") || strings.Contains(h, "..") {
		return false
	}
	return true
}

// RenderEntries formats enabled entries into hosts lines (using \n).
func RenderEntries(entries []model.HostEntry) string {
	var b strings.Builder
	for _, e := range entries {
		if !e.Enabled {
			continue
		}
		ip := strings.TrimSpace(e.IP)
		names := strings.Join(strings.Fields(e.Hostnames), " ")
		if ip == "" || names == "" {
			continue
		}
		line := fmt.Sprintf("%s %s", ip, names)
		if c := strings.TrimSpace(e.Comment); c != "" {
			// Replace newlines inside comments to keep one entry per line.
			c = strings.ReplaceAll(c, "\r", " ")
			c = strings.ReplaceAll(c, "\n", " ")
			line += " # " + c
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}

// BuildManagedBlock wraps rendered entries with start/end markers.
// If rendered is empty, an empty managed block is still produced cleanly when needed.
func BuildManagedBlock(rendered string) string {
	var b strings.Builder
	b.WriteString(StartMarker)
	b.WriteByte('\n')
	if rendered != "" {
		b.WriteString(strings.TrimSuffix(rendered, "\n"))
		b.WriteByte('\n')
	}
	b.WriteString(EndMarker)
	return b.String()
}

// Merge applies managed entries to existing hosts content according to incremental mode.
// - When incremental is true: only the block between StartMarker and EndMarker is replaced;
//   all unmanaged lines are preserved untouched. If markers do not exist yet, the managed
//   block is appended to the end of the file.
// - When incremental is false: the entire file content is replaced with the managed block.
// Line endings are normalized to \r\n for Windows and \n for Linux. UTF-8 BOM is stripped.
func Merge(existing string, entries []model.HostEntry, osType string, incremental bool) (result string, changed bool) {
	// Strip UTF-8 BOM if present.
	cleanedExisting := strings.TrimPrefix(existing, "\xef\xbb\xbf")
	// Normalize existing newlines to \n for processing.
	normalizedExisting := strings.ReplaceAll(cleanedExisting, "\r\n", "\n")
	normalizedExisting = strings.ReplaceAll(normalizedExisting, "\r", "\n")

	rendered := RenderEntries(entries)
	block := BuildManagedBlock(rendered)

	var merged string
	if !incremental {
		merged = block + "\n"
	} else {
		merged = mergeIncremental(normalizedExisting, block, rendered == "")
	}

	eol := "\n"
	if osType == model.OSWindows {
		eol = "\r\n"
	}
	finalContent := strings.ReplaceAll(merged, "\n", eol)

	return finalContent, Hash(cleanedExisting) != Hash(finalContent) || existing != finalContent
}

func mergeIncremental(existing, block string, emptyEntries bool) string {
	lines := strings.Split(existing, "\n")
	startIdx := -1
	endIdx := -1

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if startIdx == -1 && trimmed == StartMarker {
			startIdx = i
			continue
		}
		if startIdx != -1 && trimmed == EndMarker {
			endIdx = i
			break
		}
	}

	if startIdx != -1 && endIdx != -1 {
		prefix := lines[:startIdx]
		suffix := lines[endIdx+1:]

		var parts []string
		parts = append(parts, prefix...)
		if !emptyEntries {
			parts = append(parts, strings.Split(block, "\n")...)
		} else {
			// If managed entries are empty, remove the old managed block cleanly.
			// Trim one duplicate blank line right between prefix and suffix.
			if len(parts) > 0 && strings.TrimSpace(parts[len(parts)-1]) == "" && len(suffix) > 0 && strings.TrimSpace(suffix[0]) == "" {
				suffix = suffix[1:]
			}
		}
		parts = append(parts, suffix...)
		out := strings.Join(parts, "\n")
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		return out
	}

	// No existing managed block yet.
	if emptyEntries {
		if existing != "" && !strings.HasSuffix(existing, "\n") {
			return existing + "\n"
		}
		return existing
	}

	trimmedRight := strings.TrimRight(existing, "\n")
	if trimmedRight == "" {
		return block + "\n"
	}
	return trimmedRight + "\n\n" + block + "\n"
}

// Hash returns the SHA-256 hex digest of content.
func Hash(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}
