package sources

import (
	"strings"
	"testing"

	"github.com/mtsonline/serverinventory/internal/plaintext"
)

// BenchmarkRead: a source may have 64 MB.
func BenchmarkRead(b *testing.B) {
	doc := strings.Repeat("## web01.example.com\n\nDer Server steht im Keller und wird jeden Montag um drei Uhr neu gestartet, danach läuft die Sicherung.\nKontakt: Max Muster <max@example.com>\nStand: 12.03.2024\n\n- eine Liste mit etwas Text darin\n- und noch einem Punkt, der nichts sagt\n\n```\nserver { listen 80; root /srv/www; index index.html; }\n```\n\n", 700)
	x := NewIndex([]Thing{{"hosts", 1, []string{"web01.example.com"}}})
	clean := plaintext.Clean(doc, "doc")
	b.SetBytes(int64(len(clean)))
	for b.Loop() {
		Read(x, "doc", clean, nil)
		Passages(x, "doc", clean, nil)
	}
}
