package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"example.com/exchange-mcp/internal/ews"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type GetInput struct {
	Account      string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the account the ref came from, else the default account"`
	Ref          string `json:"ref" jsonschema:"ref of a message, event, or contact from a search or an earlier call; a raw EWS item ID also works together with type"`
	Type         string `json:"type,omitempty" jsonschema:"Only needed with a raw EWS ID: mail (default), event, or contact. A ref already knows its type; type=event on a meeting invitation's ref reads the calendar entry it belongs to"`
	Timezone     string `json:"timezone,omitempty" jsonschema:"event or meeting message: IANA timezone such as Europe/Copenhagen; the event or meeting also reports start_local and end_local in it"`
	IncludePhoto bool   `json:"include_photo,omitempty" jsonschema:"contact only: also return the contact's photo as an image"`
}

type GetOutput struct {
	Account string          `json:"account"`
	Type    string          `json:"type"`
	Message *MailMessage    `json:"message,omitempty"`
	Event   *EventSummary   `json:"event,omitempty"`
	Contact *ContactSummary `json:"contact,omitempty"`
}

type DownloadInput struct {
	Account        string   `json:"account,omitempty" jsonschema:"Configured account name; defaults to the account the refs came from, else the default account"`
	Ref            string   `json:"ref,omitempty" jsonschema:"ref of a message whose attachments to save, all of them"`
	AttachmentRefs []string `json:"attachment_refs,omitempty" jsonschema:"attachment_ref values from get, to save only those"`
	Destination    string   `json:"destination" jsonschema:"Absolute path of an existing local directory to save into; files are never overwritten"`
}

type DownloadOutput struct {
	Account     string                 `json:"account"`
	Attachments []DownloadedAttachment `json:"attachments"`
}

func (s *server) registerReadTools(mcpServer *mcp.Server) {
	mcp.AddTool(mcpServer, newTool[SearchInput]("exchange_search",
		"Search Exchange items of one type: mail (default), event, contact, folder, or calendar. Each result carries a ref that exchange_get and the change tools take; refs last as long as the server process. "+
			"deleted=yes finds deleted items, first in Deleted Items, then in Recoverable Items, which holds what was emptied from Deleted Items until the retention period ends (14 days by default); deleted=both searches live items first. Results from those folders report deleted_in, and exchange_move restores them. "+
			"start and end are the date range for mail (received) and events (occurrences overlapping it); live event searches require both, list expanded occurrences rather than series masters, and report scanned, the occurrences read, so a short result is evidence rather than truncation. "+
			"A deleted single occurrence of a series is not an item: get the series master to see its deleted_occurrences. Fields that do not apply to the type are refused. When more_items is true, continue with page_token.",
		true), func(ctx context.Context, _ *mcp.CallToolRequest, in SearchInput) (*mcp.CallToolResult, any, error) {
		out, err := s.search(ctx, in)
		if err != nil {
			return nil, nil, err
		}
		return nil, out, nil
	})
	mcp.AddTool(mcpServer, newTool[GetInput]("exchange_get",
		"Read one message, event, or contact by ref, including deleted ones. A message returns its body and attachment metadata with attachment_ref values for exchange_download; a meeting invitation, response, or cancellation also returns the meeting's start, end, and location, and an event_ref for its calendar entry. An invitation stored as plain mail with calendar data inside gets its meeting from that data (source icalendar). An event returns attendees, recurrence, and for a series master the start times of deleted_occurrences. A contact can include its photo.",
		true), func(ctx context.Context, _ *mcp.CallToolRequest, in GetInput) (*mcp.CallToolResult, any, error) {
		return s.get(ctx, in)
	})
	mcp.AddTool(mcpServer, newTool[DownloadInput]("exchange_download",
		"Save message attachments into an absolute local directory, either every attachment of the message ref or only the given attachment_refs. An attached email is saved as an .eml file, an attached event as .ics, and an attached contact as .vcf. File contents never pass through the model.",
		true), func(ctx context.Context, _ *mcp.CallToolRequest, in DownloadInput) (*mcp.CallToolResult, any, error) {
		out, err := s.download(ctx, in)
		if err != nil {
			return nil, nil, err
		}
		return nil, out, nil
	})
}

func (s *server) get(ctx context.Context, in GetInput) (*mcp.CallToolResult, any, error) {
	t, err := s.resolveTarget(in.Account, in.Ref, in.Type)
	if err != nil {
		// A meeting message asked for as an event leads to its calendar entry.
		if wanted, _ := itemType(in.Type); wanted == typeEvent && in.Type != "" {
			if mail, mailErr := s.resolveTarget(in.Account, in.Ref, typeMail); mailErr == nil {
				t, err = s.meetingEvent(ctx, mail)
			}
		}
		if err != nil {
			return nil, nil, err
		}
	}
	if in.Timezone != "" && t.typ != typeEvent && t.typ != typeMail {
		return nil, nil, fmt.Errorf("timezone is only used for events and meeting messages, and ref %q is a %s", in.Ref, t.typ)
	}
	if in.IncludePhoto && t.typ != typeContact {
		return nil, nil, fmt.Errorf("include_photo is only used for contacts, and ref %q is a %s", in.Ref, t.typ)
	}
	out := GetOutput{Account: t.account, Type: t.typ}
	switch t.typ {
	case typeMail:
		message, err := s.messageWithMeeting(ctx, t)
		if err != nil {
			return nil, nil, err
		}
		detailed := MailMessage{MailSummary: summarizeMessage(s.references, t.account, message, ""), Body: message.Body, BodyType: message.BodyType}
		if meeting := detailed.Meeting; meeting != nil && in.Timezone != "" {
			location, err := loadTimezone(in.Timezone)
			if err != nil {
				return nil, nil, err
			}
			meeting.StartLocal, meeting.EndLocal = localTime(meeting.Start, location), localTime(meeting.End, location)
		}
		if message.HasAttach {
			attachments, err := t.client.ListAttachments(ctx, t.id)
			if err != nil {
				return nil, nil, err
			}
			detailed.Attachments = summarizeAttachments(s.references, t.account, attachments)
		}
		out.Message = &detailed
	case typeEvent:
		location, err := loadTimezone(in.Timezone)
		if err != nil {
			return nil, nil, err
		}
		event, err := t.client.GetEvent(ctx, t.id)
		if err != nil {
			return nil, nil, err
		}
		summary := summarizeEvent(s.references, t.account, event, in.Timezone, location)
		out.Event = &summary
	case typeContact:
		contact, err := t.client.GetContact(ctx, t.id)
		if err != nil {
			return nil, nil, err
		}
		summary := s.summarizeContact(t.account, contact, "")
		out.Contact = &summary
		if in.IncludePhoto {
			photo, err := t.client.GetContactPhoto(ctx, t.id)
			if err != nil {
				return nil, nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.TextContent{Text: fmt.Sprintf("Contact %q (%s) from account %q. Photo %q, %s, %d bytes.", contact.DisplayName, summary.Reference, t.account, photo.Name, photo.ContentType, len(photo.Content))},
				&mcp.ImageContent{Data: photo.Content, MIMEType: photo.ContentType},
			}}, nil, nil
		}
	default:
		return nil, nil, fmt.Errorf("exchange_get reads messages, events, and contacts; list %ss with exchange_search type=%s", t.typ, t.typ)
	}
	return nil, out, nil
}

// messageWithMeeting reads a message. One that Exchange does not know as a
// meeting message may still carry an invitation as calendar data, a
// text/calendar part or an .ics file, whose meeting it then reports.
func (s *server) messageWithMeeting(ctx context.Context, t target) (ews.Message, error) {
	message, err := t.client.GetMessage(ctx, t.id)
	if err != nil || message.Meeting != nil || message.Size > ews.MaxMeetingMIMEBytes {
		return message, err
	}
	// Calendar data is extra; a message whose MIME cannot be read is still
	// returned.
	if meeting, err := t.client.MessageMeeting(ctx, t.id); err == nil && meeting != nil {
		message.Meeting = meeting
	}
	return message, nil
}

// meetingEvent returns the calendar entry a meeting message belongs to.
func (s *server) meetingEvent(ctx context.Context, mail target) (target, error) {
	message, err := s.messageWithMeeting(ctx, mail)
	if err != nil {
		return target{}, err
	}
	if message.Meeting == nil {
		return target{}, fmt.Errorf("ref %q names a mail that is not about a meeting; read it without type, or find events with exchange_search type=event", mail.ref)
	}
	if message.Meeting.EventID == "" {
		return target{}, fmt.Errorf("meeting %s %q has no calendar entry; exchange_get without type shows the meeting's start and end from the mail", message.Meeting.Kind, mail.ref)
	}
	return target{client: mail.client, account: mail.account, typ: typeEvent, id: message.Meeting.EventID,
		ref: s.references.rememberObject("event", mail.account, message.Meeting.EventID)}, nil
}

func (s *server) download(ctx context.Context, in DownloadInput) (DownloadOutput, error) {
	destination, err := attachmentDestination(in.Destination)
	if err != nil {
		return DownloadOutput{}, err
	}
	if (strings.TrimSpace(in.Ref) == "") == (len(in.AttachmentRefs) == 0) {
		return DownloadOutput{}, errors.New("download takes exactly one of ref or attachment_refs")
	}
	account := in.Account
	first := in.Ref
	if first == "" {
		first = in.AttachmentRefs[0]
	}
	if entry, ok := s.references.lookup(first); ok && account == "" {
		account = entry.Account
	}
	client, account, err := clientFor(s.clients, s.defaultAccount, account)
	if err != nil {
		return DownloadOutput{}, err
	}
	attachments, err := resolveAttachmentsForDownload(ctx, client, s.references, account, in.Ref, in.AttachmentRefs)
	if err != nil {
		return DownloadOutput{}, err
	}
	saved, err := saveAttachments(destination, attachments)
	return DownloadOutput{Account: account, Attachments: saved}, err
}

// itemLocation reports whether an item sits in Deleted Items or Recoverable
// Items, and is empty for a live item.
func (s *server) itemLocation(ctx context.Context, t target) (string, error) {
	parent, err := t.client.ItemParentFolder(ctx, t.id)
	if err != nil {
		return "", err
	}
	for _, phase := range deletedPhases {
		id, err := s.folderID(ctx, t, phase.Folder)
		if ews.IsFolderNotFound(err) {
			continue // a mailbox without this folder holds nothing in it
		}
		if err != nil {
			return "", err
		}
		if parent == id {
			return phase.DeletedIn, nil
		}
	}
	return "", nil
}

// folderID returns the ID of a canonical folder, remembering it per account.
func (s *server) folderID(ctx context.Context, t target, name string) (string, error) {
	key := t.account + "\x00" + name
	s.folderIDsMu.Lock()
	id, ok := s.folderIDs[key]
	s.folderIDsMu.Unlock()
	if ok {
		return id, nil
	}
	id, err := t.client.FolderID(ctx, name)
	if err != nil {
		return "", err
	}
	s.folderIDsMu.Lock()
	if s.folderIDs == nil {
		s.folderIDs = map[string]string{}
	}
	s.folderIDs[key] = id
	s.folderIDsMu.Unlock()
	return id, nil
}
