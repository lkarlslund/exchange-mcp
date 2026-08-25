package tools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"example.com/exchange-mcp/internal/ews"
)

const (
	maximumMailAttachments     = 20
	maximumMailAttachmentTotal = 50 << 20
)

type resolvedAttachment struct {
	Reference string
	File      ews.Attachment
}

type attachmentPointer struct {
	Reference string
	ID        string
	Size      int
}

func summarizeAttachments(references *referenceStore, account string, attachments []ews.Attachment) []AttachmentSummary {
	out := make([]AttachmentSummary, 0, len(attachments))
	for _, attachment := range attachments {
		out = append(out, AttachmentSummary{
			Reference:   references.rememberObject("attachment", account, attachment.ID),
			Name:        attachment.Name,
			ContentType: attachment.ContentType,
			Size:        attachment.Size,
		})
	}
	return out
}

func resolveAttachmentsForDownload(ctx context.Context, client *ews.Client, references *referenceStore, account, messageReference string, attachmentReferences []string) ([]resolvedAttachment, error) {
	refs := make([]attachmentPointer, 0, len(attachmentReferences))
	if strings.TrimSpace(messageReference) != "" {
		messageID, err := references.resolveObject("message", account, messageReference)
		if err != nil {
			return nil, err
		}
		attachments, err := client.ListAttachments(ctx, messageID)
		if err != nil {
			return nil, err
		}
		for _, attachment := range attachments {
			refs = append(refs, attachmentPointer{
				Reference: references.rememberObject("attachment", account, attachment.ID),
				ID:        attachment.ID,
				Size:      attachment.Size,
			})
		}
	} else {
		seen := make(map[string]struct{}, len(attachmentReferences))
		for _, reference := range attachmentReferences {
			if _, exists := seen[reference]; exists {
				continue
			}
			id, err := references.resolveObject("attachment", account, reference)
			if err != nil {
				return nil, err
			}
			seen[reference] = struct{}{}
			refs = append(refs, attachmentPointer{Reference: reference, ID: id})
		}
	}
	if len(refs) > maximumMailAttachments {
		return nil, fmt.Errorf("download contains %d attachments; maximum is %d", len(refs), maximumMailAttachments)
	}

	out := make([]resolvedAttachment, 0, len(refs))
	total := 0
	for _, ref := range refs {
		if ref.Size > ews.MaxMailAttachmentBytes {
			return nil, fmt.Errorf("attachment exceeds %d MiB", ews.MaxMailAttachmentBytes>>20)
		}
		attachment, err := client.GetAttachment(ctx, ref.ID)
		if err != nil {
			return nil, err
		}
		total += len(attachment.Content)
		if total > maximumMailAttachmentTotal {
			return nil, fmt.Errorf("downloaded attachments exceed %d MiB in total", maximumMailAttachmentTotal>>20)
		}
		out = append(out, resolvedAttachment{Reference: ref.Reference, File: attachment})
	}
	return out, nil
}

func attachmentDestination(path string) (string, error) {
	path = strings.TrimSpace(path)
	if !filepath.IsAbs(path) {
		return "", errors.New("attachment destination must be an absolute directory")
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("open attachment destination: %w", err)
	}
	if !info.IsDir() {
		return "", errors.New("attachment destination must be a directory")
	}
	return filepath.Clean(path), nil
}

func saveAttachments(destination string, attachments []resolvedAttachment) ([]DownloadedAttachment, error) {
	created := make([]string, 0, len(attachments))
	out := make([]DownloadedAttachment, 0, len(attachments))
	for _, attachment := range attachments {
		path, err := writeUniqueAttachment(destination, attachment.File.Name, attachment.File.Content)
		if err != nil {
			for _, createdPath := range created {
				_ = os.Remove(createdPath)
			}
			return nil, err
		}
		created = append(created, path)
		out = append(out, DownloadedAttachment{
			AttachmentSummary: AttachmentSummary{
				Reference:   attachment.Reference,
				Name:        attachment.File.Name,
				ContentType: attachment.File.ContentType,
				Size:        len(attachment.File.Content),
			},
			Path: path,
		})
	}
	return out, nil
}

func writeUniqueAttachment(destination, name string, content []byte) (string, error) {
	name = safeAttachmentName(name)
	extension := filepath.Ext(name)
	stem := strings.TrimSuffix(name, extension)
	for number := 0; number < 10_000; number++ {
		candidateName := name
		if number > 0 {
			candidateName = fmt.Sprintf("%s (%d)%s", stem, number+1, extension)
		}
		path := filepath.Join(destination, candidateName)
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("create attachment %q: %w", candidateName, err)
		}
		_, writeErr := file.Write(content)
		closeErr := file.Close()
		if writeErr != nil || closeErr != nil {
			_ = os.Remove(path)
			return "", fmt.Errorf("write attachment %q: %w", candidateName, errors.Join(writeErr, closeErr))
		}
		return path, nil
	}
	return "", fmt.Errorf("could not choose an unused filename for %q", name)
}

func safeAttachmentName(name string) string {
	name = strings.ReplaceAll(strings.TrimSpace(name), `\`, "_")
	name = filepath.Base(name)
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '_'
		}
		return r
	}, name)
	if name == "" || name == "." || name == string(filepath.Separator) {
		return "attachment.bin"
	}
	return name
}

func readMailAttachments(paths []string) ([]ews.OutboundAttachment, error) {
	if len(paths) > maximumMailAttachments {
		return nil, fmt.Errorf("send contains %d attachments; maximum is %d", len(paths), maximumMailAttachments)
	}
	out := make([]ews.OutboundAttachment, 0, len(paths))
	total := 0
	for _, path := range paths {
		path = strings.TrimSpace(path)
		if !filepath.IsAbs(path) {
			return nil, fmt.Errorf("mail attachment path %q must be absolute", path)
		}
		file, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("open mail attachment %q: %w", path, err)
		}
		info, err := file.Stat()
		if err != nil {
			_ = file.Close()
			return nil, fmt.Errorf("stat mail attachment %q: %w", path, err)
		}
		if !info.Mode().IsRegular() {
			_ = file.Close()
			return nil, fmt.Errorf("mail attachment %q is not a regular file", path)
		}
		if info.Size() > ews.MaxMailAttachmentBytes {
			_ = file.Close()
			return nil, fmt.Errorf("mail attachment %q exceeds %d MiB", path, ews.MaxMailAttachmentBytes>>20)
		}
		content, readErr := io.ReadAll(io.LimitReader(file, ews.MaxMailAttachmentBytes+1))
		closeErr := file.Close()
		if err := errors.Join(readErr, closeErr); err != nil {
			return nil, fmt.Errorf("read mail attachment %q: %w", path, err)
		}
		if len(content) > ews.MaxMailAttachmentBytes {
			return nil, fmt.Errorf("mail attachment %q exceeds %d MiB", path, ews.MaxMailAttachmentBytes>>20)
		}
		total += len(content)
		if total > maximumMailAttachmentTotal {
			return nil, fmt.Errorf("mail attachments exceed %d MiB in total", maximumMailAttachmentTotal>>20)
		}
		contentType := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
		if contentType == "" {
			contentType = http.DetectContentType(content)
		}
		out = append(out, ews.OutboundAttachment{Name: filepath.Base(path), ContentType: contentType, Content: content})
	}
	return out, nil
}
