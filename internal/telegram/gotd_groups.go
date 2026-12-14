package telegram

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	gotd "github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/telegram/query/dialogs"
	"github.com/gotd/td/telegram/query/messages"
	"github.com/gotd/td/tg"
)

// ListGroups returns all Telegram groups, supergroups, and channels the signed-in account belongs to.
func (c *GotdClient) ListGroups(ctx context.Context) ([]ChatGroup, error) {
	c.mu.RLock()
	td, stage := c.client, c.status.Stage
	c.mu.RUnlock()
	if td == nil || (stage != "channel" && stage != "ready") {
		return nil, ErrNotConnected
	}

	iter := dialogs.NewQueryBuilder(td.API()).GetDialogs().BatchSize(100).Iter()
	var out []ChatGroup
	seen := make(map[string]bool)
	for iter.Next(ctx) {
		entry := iter.Value()
		switch peer := entry.Peer.(type) {
		case *tg.InputPeerChat:
			chat, ok := entry.Entities.Chat(peer.ChatID)
			if !ok || chat == nil || chat.Deactivated || chat.Left {
				continue
			}
			id := fmt.Sprintf("chat:%d", chat.ID)
			if seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, ChatGroup{
				ID:    id,
				Title: chat.Title,
				Kind:  "group",
			})
		case *tg.InputPeerChannel:
			ch, ok := entry.Entities.Channel(peer.ChannelID)
			if !ok || ch == nil || ch.Left {
				continue
			}
			id := fmt.Sprintf("channel:%d", ch.ID)
			if seen[id] {
				continue
			}
			seen[id] = true
			kind := "channel"
			if ch.Megagroup {
				kind = "supergroup"
			}
			out = append(out, ChatGroup{
				ID:       id,
				Title:    ch.Title,
				Kind:     kind,
				Username: ch.Username,
			})
		}
	}
	if iter.Err() != nil {
		return nil, errors.New("could not list Telegram groups")
	}
	return out, nil
}

// ExportGroupMessages reads recent messages and downloads matching photos/files from a Telegram group
// into destDir (read-only export for local AI agent inspection).
func (c *GotdClient) ExportGroupMessages(ctx context.Context, groupID, destDir, fileFilter string, maxMessages, maxMedia int) ([]GroupMessage, []string, error) {
	c.mu.RLock()
	td, stage := c.client, c.status.Stage
	c.mu.RUnlock()
	if td == nil || (stage != "channel" && stage != "ready") {
		return nil, nil, ErrNotConnected
	}

	if maxMessages <= 0 {
		maxMessages = 200
	}
	if maxMedia <= 0 {
		maxMedia = 50
	}

	peer, err := c.resolveGroupPeer(ctx, td, groupID)
	if err != nil {
		return nil, nil, err
	}

	mediaDir := filepath.Join(destDir, "media")
	if err := os.MkdirAll(mediaDir, 0o700); err != nil {
		return nil, nil, err
	}

	iter := messages.NewQueryBuilder(td.API()).GetHistory(peer).BatchSize(100).Iter()
	var (
		exported    []GroupMessage
		stagedPaths []string
		mediaCount  int
	)

	for iter.Next(ctx) && len(exported) < maxMessages {
		elem := iter.Value()
		msg, ok := elem.Msg.(*tg.Message)
		if !ok || msg == nil {
			continue
		}

		sender := resolveSenderName(msg, elem)
		gm := GroupMessage{
			MessageID: msg.ID,
			Sender:    sender,
			Text:      strings.TrimSpace(msg.Message),
			Timestamp: time.Unix(int64(msg.Date), 0).UTC(),
		}

		if mediaCount < maxMedia && msg.Media != nil {
			switch media := msg.Media.(type) {
			case *tg.MessageMediaPhoto:
				gm.HasPhoto = true
				if fileFilter == "" || fileFilter == "all" || fileFilter == "images" {
					if photo, ok := media.Photo.AsNotEmpty(); ok {
						thumbSize := largestPhotoSize(photo)
						relPath := fmt.Sprintf("media/msg-%d.jpg", msg.ID)
						absPath := filepath.Join(destDir, filepath.FromSlash(relPath))
						loc := &tg.InputPhotoFileLocation{
							ID:            photo.ID,
							AccessHash:    photo.AccessHash,
							FileReference: photo.FileReference,
							ThumbSize:     thumbSize,
						}
						if _, dlErr := downloader.NewDownloader().Download(td.API(), loc).ToPath(ctx, absPath); dlErr == nil {
							_ = os.Chmod(absPath, 0o400)
							gm.MediaFile = relPath
							stagedPaths = append(stagedPaths, relPath)
							mediaCount++
						}
					}
				}
			case *tg.MessageMediaDocument:
				if doc, ok := media.Document.AsNotEmpty(); ok {
					fileName := documentFileName(doc, msg.ID)
					if groupMediaMatchesFilter(fileName, doc.MimeType, fileFilter) && doc.Size <= 25*1024*1024 {
						relPath := "media/" + sanitizeMediaFilename(fileName)
						absPath := filepath.Join(destDir, filepath.FromSlash(relPath))
						if _, dlErr := downloader.NewDownloader().Download(td.API(), doc.AsInputDocumentFileLocation()).ToPath(ctx, absPath); dlErr == nil {
							_ = os.Chmod(absPath, 0o400)
							gm.MediaFile = relPath
							gm.HasPhoto = strings.HasPrefix(doc.MimeType, "image/")
							stagedPaths = append(stagedPaths, relPath)
							mediaCount++
						}
					}
				}
			}
		}

		if gm.Text != "" || gm.MediaFile != "" {
			exported = append(exported, gm)
		}
	}
	if iter.Err() != nil {
		return nil, nil, errors.New("could not read Telegram group history")
	}

	// Write chronological transcript to destDir/messages.txt
	if err := writeGroupTranscript(destDir, exported); err == nil {
		stagedPaths = append([]string{"messages.txt"}, stagedPaths...)
	}
	return exported, stagedPaths, nil
}

func (c *GotdClient) resolveGroupPeer(ctx context.Context, td *gotd.Client, groupID string) (tg.InputPeerClass, error) {
	kind, rawID, ok := strings.Cut(strings.TrimSpace(groupID), ":")
	if !ok {
		return nil, fmt.Errorf("invalid Telegram group ID %q", groupID)
	}
	numID, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid Telegram group ID %q", groupID)
	}

	iter := dialogs.NewQueryBuilder(td.API()).GetDialogs().BatchSize(100).Iter()
	for iter.Next(ctx) {
		entry := iter.Value()
		switch peer := entry.Peer.(type) {
		case *tg.InputPeerChat:
			if kind == "chat" && peer.ChatID == numID {
				return peer, nil
			}
		case *tg.InputPeerChannel:
			if kind == "channel" && peer.ChannelID == numID {
				return peer, nil
			}
		}
	}
	if iter.Err() != nil {
		return nil, errors.New("could not search Telegram dialogs")
	}
	return nil, errors.New("Telegram group not found in your account dialogs")
}

func resolveSenderName(msg *tg.Message, elem messages.Elem) string {
	entities := elem.Entities
	if msg.FromID == nil {
		return "Group"
	}
	switch from := msg.FromID.(type) {
	case *tg.PeerUser:
		if u, ok := entities.User(from.UserID); ok && u != nil {
			name := strings.TrimSpace(u.FirstName + " " + u.LastName)
			if u.Username != "" {
				if name != "" {
					return fmt.Sprintf("%s (@%s)", name, u.Username)
				}
				return "@" + u.Username
			}
			if name != "" {
				return name
			}
		}
		return fmt.Sprintf("user:%d", from.UserID)
	case *tg.PeerChannel:
		if ch, ok := entities.Channel(from.ChannelID); ok && ch != nil {
			return ch.Title
		}
		return fmt.Sprintf("channel:%d", from.ChannelID)
	default:
		return "Member"
	}
}

func largestPhotoSize(photo *tg.Photo) string {
	best := ""
	bestArea := -1
	for _, s := range photo.Sizes {
		switch v := s.(type) {
		case *tg.PhotoSize:
			if area := v.W * v.H; area > bestArea {
				bestArea = area
				best = v.Type
			}
		case *tg.PhotoSizeProgressive:
			if area := v.W * v.H; area > bestArea {
				bestArea = area
				best = v.Type
			}
		}
	}
	return best
}

func documentFileName(doc *tg.Document, msgID int) string {
	for _, attr := range doc.Attributes {
		if fn, ok := attr.(*tg.DocumentAttributeFilename); ok && strings.TrimSpace(fn.FileName) != "" {
			return fmt.Sprintf("msg-%d-%s", msgID, fn.FileName)
		}
	}
	ext := ".bin"
	if strings.HasPrefix(doc.MimeType, "image/png") {
		ext = ".png"
	} else if strings.HasPrefix(doc.MimeType, "image/jpeg") {
		ext = ".jpg"
	} else if strings.HasPrefix(doc.MimeType, "image/webp") {
		ext = ".webp"
	} else if doc.MimeType == "application/pdf" {
		ext = ".pdf"
	}
	return fmt.Sprintf("msg-%d%s", msgID, ext)
}

func sanitizeMediaFilename(name string) string {
	base := path.Base(strings.ReplaceAll(name, `\`, "/"))
	base = strings.ReplaceAll(base, "..", "_")
	if base == "" || base == "." || base == "/" {
		return "file.bin"
	}
	return base
}

func groupMediaMatchesFilter(name, mimeType, filter string) bool {
	ext := strings.ToLower(path.Ext(name))
	isImg := strings.HasPrefix(mimeType, "image/") || ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".webp" || ext == ".gif"
	isDoc := ext == ".txt" || ext == ".md" || ext == ".pdf" || ext == ".csv" || ext == ".json" || ext == ".doc" || ext == ".docx" || ext == ".xls" || ext == ".xlsx"
	switch strings.ToLower(strings.TrimSpace(filter)) {
	case "images":
		return isImg
	case "docs":
		return isDoc
	default:
		return isImg || isDoc
	}
}

func writeGroupTranscript(destDir string, msgs []GroupMessage) error {
	var b strings.Builder
	b.WriteString("# Telegram Group Messages Export (chronological)\n\n")
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		fmt.Fprintf(&b, "[%s] %s (msg #%d):", m.Timestamp.Format(time.RFC3339), m.Sender, m.MessageID)
		if m.Text != "" {
			fmt.Fprintf(&b, " %s", m.Text)
		}
		if m.MediaFile != "" {
			fmt.Fprintf(&b, " [file: %s]", m.MediaFile)
		}
		b.WriteByte('\n')
	}
	p := filepath.Join(destDir, "messages.txt")
	if err := os.WriteFile(p, []byte(b.String()), 0o400); err != nil {
		return err
	}
	return nil
}
