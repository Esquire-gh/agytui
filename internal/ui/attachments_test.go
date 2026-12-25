package ui

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func withMockClipboardImage(t *testing.T, data []byte, mime string) {
	t.Helper()
	orig := clipboardReadImage
	clipboardReadImage = func() ([]byte, string, error) {
		if len(data) == 0 {
			return nil, "", os.ErrNotExist
		}
		return data, mime, nil
	}
	t.Cleanup(func() { clipboardReadImage = orig })
}

func samplePNG() []byte {
	// Valid PNG magic header + tiny payload for unit testing.
	return []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R', 1, 2, 3, 4}
}

func TestCtrlVPastesClipboardImageAndBackspaceRemovesIt(t *testing.T) {
	png := samplePNG()
	withMockClipboardImage(t, png, "image/png")

	m := newFakeModel()
	m.width, m.height = 100, 28
	m.layout()

	// ctrl+v attaches screenshot from clipboard
	m.Update(tea.KeyPressMsg{Code: 'v', Mod: tea.ModCtrl})
	if len(m.attachments) != 1 {
		t.Fatalf("expected 1 image attachment, got %d", len(m.attachments))
	}
	if m.attachments[0].mimeType != "image/png" || m.attachments[0].name != "clipboard-1.png" {
		t.Fatalf("unexpected attachment: %+v", m.attachments[0])
	}
	block := m.attachments[0].toPromptBlock()
	if block["type"] != "image" || block["mimeType"] != "image/png" || block["data"] != base64.StdEncoding.EncodeToString(png) {
		t.Fatalf("unexpected ACP prompt block: %+v", block)
	}

	comp := ansi.Strip(m.composerView())
	if !strings.Contains(comp, "clipboard-1.png") {
		t.Fatalf("expected attachment strip in composerView:\n%s", comp)
	}

	// Backspace on empty composer removes last attached image
	m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if len(m.attachments) != 0 {
		t.Fatalf("expected backspace on empty composer to remove attachment, still have %d", len(m.attachments))
	}
}

func TestDragDropEscapedImagePathAttachesWithoutInsertingText(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "My Screenshot 1.png")
	if err := os.WriteFile(imgPath, samplePNG(), 0o644); err != nil {
		t.Fatalf("write png: %v", err)
	}

	m := newFakeModel()
	m.width, m.height = 100, 28
	m.cwd = dir
	m.layout()

	// Simulate Finder drag-and-drop with backslash-escaped spaces
	escaped := strings.ReplaceAll(imgPath, " ", `\ `)
	m.Update(tea.PasteMsg{Content: escaped})

	if len(m.attachments) != 1 || m.attachments[0].name != "My Screenshot 1.png" {
		t.Fatalf("expected dragged image to attach, got %+v", m.attachments)
	}
	if m.input.Value() != "" {
		t.Fatalf("dragged image path should not be pasted as raw text, got %q", m.input.Value())
	}

	// Normal non-image paste still inserts text normally
	m.Update(tea.PasteMsg{Content: "what is in this image?"})
	if m.input.Value() != "what is in this image?" {
		t.Fatalf("expected normal text paste, got %q", m.input.Value())
	}
}

func TestImageSlashCommandAndQueuePreservesImages(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "diagram.png")
	if err := os.WriteFile(imgPath, samplePNG(), 0o644); err != nil {
		t.Fatalf("write png: %v", err)
	}

	m := newFakeModel()
	m.width, m.height = 100, 28
	m.cwd = dir
	m.layout()

	// /image relative path attaches it
	m.submit("/image diagram.png")
	if len(m.attachments) != 1 || m.attachments[0].name != "diagram.png" {
		t.Fatalf("expected /image to attach diagram.png, got %+v", m.attachments)
	}

	// Queueing while busy preserves the attached image
	m.busy = true
	m.input.SetValue("explain this diagram")
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(m.attachments) != 0 {
		t.Fatalf("expected attachments to move into queue, still have %d", len(m.attachments))
	}
	if len(m.queue) != 1 || len(m.queue[0].images) != 1 || m.queue[0].images[0].name != "diagram.png" {
		t.Fatalf("expected queued prompt with image, got %+v", m.queue)
	}
	comp := ansi.Strip(m.composerView())
	if !strings.Contains(comp, "[🖼 1]") {
		t.Fatalf("expected queue strip to show image badge:\n%s", comp)
	}

	// Popping queued prompt with Up restores both text and image
	m.handleKey(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.input.Value() != "explain this diagram" || len(m.attachments) != 1 {
		t.Fatalf("expected Up to restore text and image, got text=%q imgs=%d", m.input.Value(), len(m.attachments))
	}

	// User block renders image badge cleanly
	m.busy = false
	m.blocks = append(m.blocks, &block{kind: bkUser, text: "explain this", images: []string{"diagram.png (20 B)"}})
	body := ansi.Strip(m.bodyLines())
	if !strings.Contains(body, "🖼 diagram.png (20 B)") {
		t.Fatalf("expected user card to render attached image badge:\n%s", body)
	}
}
