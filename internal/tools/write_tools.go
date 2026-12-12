package tools

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"example.com/exchange-mcp/internal/ews"
	"example.com/exchange-mcp/internal/imagescale"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type CreateInput struct {
	Account string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the configured default account"`
	Type    string `json:"type,omitempty" jsonschema:"What to create: event, contact, folder, or calendar. Mail is sent with exchange_send instead"`
	EventFields
	ContactFields
	PhotoPath string `json:"photo_path,omitempty" jsonschema:"contact: absolute local path of a JPEG, PNG, or GIF photo up to 5 MiB; the file is read directly, never through the model"`
	Name      string `json:"name,omitempty" jsonschema:"folder or calendar: display name; required"`
	Parent    string `json:"parent,omitempty" jsonschema:"folder: parent folder as a ref, canonical name such as inbox, or path; defaults to the top of the mailbox"`
	Timezone  string `json:"timezone,omitempty" jsonschema:"event: IANA timezone in which to also report the stored event's start_local and end_local"`
}

type UpdateInput struct {
	Account   string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the account the ref came from"`
	Ref       string `json:"ref" jsonschema:"ref of the message, event, contact, or folder to change; a raw EWS ID also works together with type"`
	Type      string `json:"type,omitempty" jsonschema:"Only needed with a raw EWS ID: mail (default), event, contact, or folder"`
	ChangeKey string `json:"change_key,omitempty" jsonschema:"event or contact: change key from get, to refuse the update if the item changed since; read automatically when omitted"`
	IsRead    *bool  `json:"is_read,omitempty" jsonschema:"mail: true marks the message read, false unread"`
	EventFields
	SendMeetingUpdates *bool `json:"send_meeting_updates,omitempty" jsonschema:"event: send updates to attendees; omitted sends them only when the event has attendees, and false never does"`
	AllOccurrences     *bool `json:"all_occurrences,omitempty" jsonschema:"event: change the whole series; the ref must be a series master, which search results are not, as they list occurrences"`
	ContactFields
	PhotoPath   string `json:"photo_path,omitempty" jsonschema:"contact: absolute local path of a new JPEG, PNG, or GIF photo up to 5 MiB"`
	RemovePhoto bool   `json:"remove_photo,omitempty" jsonschema:"contact: remove the contact's photo"`
	Name        string `json:"name,omitempty" jsonschema:"folder: new display name"`
	Timezone    string `json:"timezone,omitempty" jsonschema:"event: IANA timezone in which to also report the stored event's start_local and end_local"`
}

type DeleteInput struct {
	Account string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the account the ref came from"`
	Ref     string `json:"ref" jsonschema:"ref of the message, event, contact, folder, or calendar to delete; a raw EWS ID also works together with type"`
	Type    string `json:"type,omitempty" jsonschema:"Only needed with a raw EWS ID: mail (default), event, contact, folder, or calendar"`
}

type MoveInput struct {
	Account     string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the account the ref came from"`
	Ref         string `json:"ref" jsonschema:"ref of the message, event, contact, folder, or calendar to move; a raw EWS ID also works together with type"`
	Type        string `json:"type,omitempty" jsonschema:"Only needed with a raw EWS ID: mail (default), event, contact, folder, or calendar"`
	Destination string `json:"destination" jsonschema:"Where to move it: a folder or calendar ref, a canonical name such as inbox, calendar, contacts, or msgfolderroot, or a mail folder path such as Archives/2020"`
}

type SendInput struct {
	Account     string   `json:"account,omitempty" jsonschema:"Configured account name; defaults to the account ref came from, else the default account"`
	Mode        string   `json:"mode,omitempty" jsonschema:"new (default without ref), reply (default with ref: the sender only), reply_all (the sender and every other recipient), or forward"`
	Ref         string   `json:"ref,omitempty" jsonschema:"ref of the message to reply to or forward; required by reply, reply_all, and forward"`
	To          []string `json:"to,omitempty" jsonschema:"Recipient addresses. Required by new and forward; on a reply they are added to the recipients Exchange takes from the original"`
	CC          []string `json:"cc,omitempty" jsonschema:"Addresses to copy; on a reply they are added to the original's"`
	Subject     string   `json:"subject,omitempty" jsonschema:"Subject of a new message; required by new. Replies and forwards get RE: or FW: and the original subject"`
	Body        string   `json:"body" jsonschema:"Plain-text body; on a reply or forward Exchange quotes the original below it"`
	Attachments []string `json:"attachments,omitempty" jsonschema:"Absolute local file paths to attach; the files are read directly, never through the model. A forward keeps the original's attachments"`
	Draft       bool     `json:"draft,omitempty" jsonschema:"Save the message in Drafts instead of sending it, so the user can review and send it themselves; the result's ref names the draft"`
	ScaleImages bool     `json:"scale_images,omitempty" jsonschema:"Shrink JPEG, PNG, and WebP attachments so their longest side fits max_image_px before sending, applying the photo's rotation. JPEG and WebP are sent as JPEG and PNG stays PNG; other files, HEIC included, are sent unchanged"`
	MaxImagePx  int      `json:"max_image_px,omitempty" jsonschema:"Longest side in pixels for scale_images, from 200 to 8000; defaults to 1600. Setting it also turns scale_images on"`
}

type RespondInput struct {
	Account  string `json:"account,omitempty" jsonschema:"Configured account name; defaults to the account the ref came from"`
	Ref      string `json:"ref" jsonschema:"ref of the event or invitation to answer"`
	Response string `json:"response" jsonschema:"accept, tentative, or decline"`
}

// ChangeOutput reports a change to anything but an event, which reports
// more through EventMutationOutput.
type ChangeOutput struct {
	Account   string   `json:"account"`
	Success   bool     `json:"success"`
	Type      string   `json:"type"`
	Reference string   `json:"ref,omitempty"`
	Changed   []string `json:"changed,omitempty"`
	Note      string   `json:"note,omitempty"`
}

type SendOutput struct {
	Account         string         `json:"account"`
	Success         bool           `json:"success"`
	Mode            string         `json:"mode"`
	Sent            bool           `json:"sent"`
	Reference       string         `json:"ref,omitempty"`
	AttachmentCount int            `json:"attachment_count,omitempty"`
	Images          []ImageScaling `json:"images,omitempty"`
	Note            string         `json:"note,omitempty"`
}

func (s *server) registerWriteTools(mcpServer *mcp.Server) {
	if s.mutable.anyItems() {
		scopes := s.writableTypes()
		mcp.AddTool(mcpServer, newTool[CreateInput]("exchange_create",
			"Create an event, contact, folder, or calendar ("+scopes+" are writable here). Only the fields of the chosen type are accepted. An event with attendees sends them invitations."+mutationWarning,
			false), func(ctx context.Context, _ *mcp.CallToolRequest, in CreateInput) (*mcp.CallToolResult, any, error) {
			return wrap(s.create(ctx, in))
		})
		mcp.AddTool(mcpServer, newTool[UpdateInput]("exchange_update",
			"Change a message, event, contact, or folder by ref ("+scopes+" are writable here). update is a patch: only the supplied fields change, and the rest are kept. mail: is_read. event: event fields, returning the stored event; attendees are notified unless send_meeting_updates is false. contact: contact fields, where an empty string \"\" clears that field (all but display_name), photo_path, or remove_photo. folder: name renames it."+mutationWarning,
			false), func(ctx context.Context, _ *mcp.CallToolRequest, in UpdateInput) (*mcp.CallToolResult, any, error) {
			return wrap(s.update(ctx, in))
		})
		mcp.AddTool(mcpServer, newTool[DeleteInput]("exchange_delete",
			"Delete a message, event, contact, folder, or calendar by ref ("+scopes+" are writable here). A live item or folder moves to Deleted Items; deleting a meeting sends cancellations to its attendees. An item already in Deleted Items moves to Recoverable Items, where exchange_search deleted=yes still finds it until the retention period ends. A folder that an Inbox rule files mail into is refused."+mutationWarning,
			false), func(ctx context.Context, _ *mcp.CallToolRequest, in DeleteInput) (*mcp.CallToolResult, any, error) {
			return wrap(s.delete(ctx, in))
		})
		mcp.AddTool(mcpServer, newTool[MoveInput]("exchange_move",
			"Move a message, event, contact, folder, or calendar by ref into another folder ("+scopes+" are writable here). Moving a deleted item out of Deleted Items or Recoverable Items restores it, without notifying anyone. The moved item gets a new ref."+mutationWarning,
			false), func(ctx context.Context, _ *mcp.CallToolRequest, in MoveInput) (*mcp.CallToolResult, any, error) {
			return wrap(s.move(ctx, in))
		})
	}
	if s.mutable.Mailbox {
		mcp.AddTool(mcpServer, newTool[SendInput]("exchange_send",
			"Send plain-text mail: a new message, or with ref a reply, reply_all, or forward of an existing message. Exchange builds a reply or forward from the original, so it stays in the same conversation thread, quotes the original, and takes its RE:/FW: subject and its recipients from it; use this instead of a new message whenever answering mail. Local files attach by absolute path, and scale_images shrinks photos before they are attached. A copy is saved in Sent Items. draft saves the message in Drafts instead of sending it."+mutationWarning,
			false), func(ctx context.Context, _ *mcp.CallToolRequest, in SendInput) (*mcp.CallToolResult, any, error) {
			return wrap(s.send(ctx, in))
		})
	}
	if s.mutable.Calendar {
		mcp.AddTool(mcpServer, newTool[RespondInput]("exchange_respond",
			"Accept, tentatively accept, or decline a meeting invitation by event ref. The organizer is told."+mutationWarning,
			false), func(ctx context.Context, _ *mcp.CallToolRequest, in RespondInput) (*mcp.CallToolResult, any, error) {
			return wrap(s.respond(ctx, in))
		})
	}
}

func wrap[T any](out T, err error) (*mcp.CallToolResult, any, error) {
	if err != nil {
		return nil, nil, err
	}
	return nil, out, nil
}

// writableTypes names the types the mutable setting allows changing.
func (s *server) writableTypes() string {
	var types []string
	for _, typ := range itemTypes {
		if s.mutable.allows(typ) {
			types = append(types, typ)
		}
	}
	return strings.Join(types, ", ")
}

func (s *server) requireMutable(typ string) error {
	if !s.mutable.allows(typ) {
		return fmt.Errorf("changing %s items is not allowed by this server's mutable setting; writable types: %s", typ, s.writableTypes())
	}
	return nil
}

// refuseFields fails when fields that do not apply to the type were supplied.
func refuseFields(typ string, supplied map[string]bool) error {
	var names []string
	for name, set := range supplied {
		if set {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	return errors.New(notUsed(names, "for type "+typ))
}

// notUsed says that the named fields do not apply, as in "sender is not
// used when searching type event; leave it out".
func notUsed(names []string, context string) string {
	if len(names) == 1 {
		return names[0] + " is not used " + context + "; leave it out"
	}
	return strings.Join(names, ", ") + " are not used " + context + "; leave them out"
}

func (s *server) create(ctx context.Context, in CreateInput) (any, error) {
	typ, err := itemType(in.Type)
	if err != nil {
		return nil, err
	}
	if typ == typeMail {
		return nil, errors.New("exchange_create makes events, contacts, folders, and calendars; pass type, or send mail with exchange_send")
	}
	if err := s.requireMutable(typ); err != nil {
		return nil, err
	}
	client, account, err := clientFor(s.clients, s.defaultAccount, in.Account)
	if err != nil {
		return nil, err
	}
	events, contacts := in.EventFields.supplied(), in.ContactFields.supplied()
	switch typ {
	case typeEvent:
		if err := refuseFields(typ, map[string]bool{"contact fields": contacts, "photo_path": in.PhotoPath != "", "name": in.Name != "", "parent": in.Parent != ""}); err != nil {
			return nil, err
		}
		location, err := loadTimezone(in.Timezone)
		if err != nil {
			return nil, err
		}
		event, changed := eventFromFields(in.EventFields, "", "")
		for name, value := range map[string]string{"subject": event.Subject, "start": event.Start, "end": event.End} {
			if err := requireString(name, value); err != nil {
				return nil, err
			}
		}
		out := EventMutationOutput{Account: account, Changed: changed, Attendees: len(event.RequiredAttendees) + len(event.OptionalAttendees), MeetingUpdates: "SendToNone"}
		if out.Attendees > 0 {
			out.MeetingUpdates = ews.MeetingUpdatesAll
		}
		id, err := client.CreateEvent(ctx, event)
		if err != nil {
			return nil, err
		}
		s.finishEventChange(ctx, client, &out, id, in.Timezone, location)
		return out, nil
	case typeContact:
		if err := refuseFields(typ, map[string]bool{"event fields": events, "name": in.Name != "", "parent": in.Parent != "", "timezone": in.Timezone != ""}); err != nil {
			return nil, err
		}
		var contact ews.Contact
		changed := in.ContactFields.apply(&contact)
		if err := requireString("display_name", contact.DisplayName); err != nil {
			return nil, err
		}
		var photo []byte
		if in.PhotoPath != "" {
			if photo, err = readContactPhoto(in.PhotoPath); err != nil {
				return nil, err
			}
		}
		id, err := client.CreateContact(ctx, contact)
		if err != nil {
			return nil, err
		}
		out := ChangeOutput{Account: account, Success: true, Type: typ, Reference: s.references.rememberObject("contact", account, id), Changed: changed}
		if photo != nil {
			if err := client.SetContactPhoto(ctx, id, photo); err != nil {
				return out, fmt.Errorf("the contact was created as %s, but setting its photo failed: %w", out.Reference, err)
			}
			out.Changed = append(out.Changed, "photo")
		}
		return out, nil
	default:
		if err := refuseFields(typ, map[string]bool{"event fields": events, "contact fields": contacts, "photo_path": in.PhotoPath != "", "timezone": in.Timezone != "", "parent": typ == typeCalendar && in.Parent != ""}); err != nil {
			return nil, err
		}
		if err := requireString("name", in.Name); err != nil {
			return nil, err
		}
		var id string
		if typ == typeCalendar {
			id, err = client.CreateCalendar(ctx, in.Name)
		} else {
			parent, resolveErr := s.resolveFolderValue(account, in.Parent)
			if resolveErr != nil {
				return nil, resolveErr
			}
			if parent != "" {
				if parent, err = client.ResolveMailFolder(ctx, parent); err != nil {
					return nil, err
				}
			}
			id, err = client.CreateMailFolder(ctx, parent, in.Name)
		}
		if err != nil {
			return nil, err
		}
		return ChangeOutput{Account: account, Success: true, Type: typ, Reference: s.references.rememberObject(referenceKinds[typ], account, id), Changed: []string{"name"}}, nil
	}
}

func (s *server) update(ctx context.Context, in UpdateInput) (any, error) {
	t, err := s.resolveTarget(in.Account, in.Ref, in.Type)
	if err != nil {
		return nil, err
	}
	if err := s.requireMutable(t.typ); err != nil {
		return nil, err
	}
	events, contacts := in.EventFields.supplied(), in.ContactFields.supplied()
	eventOnly := map[string]bool{"event fields": events, "send_meeting_updates": in.SendMeetingUpdates != nil, "all_occurrences": in.AllOccurrences != nil, "timezone": in.Timezone != ""}
	contactOnly := map[string]bool{"contact fields": contacts, "photo_path": in.PhotoPath != "", "remove_photo": in.RemovePhoto}
	switch t.typ {
	case typeMail:
		if err := refuseFields(t.typ, merge(eventOnly, contactOnly, map[string]bool{"change_key": in.ChangeKey != "", "name": in.Name != ""})); err != nil {
			return nil, err
		}
		if in.IsRead == nil {
			return nil, errors.New("is_read is the only change a message takes, and it is missing")
		}
		if err := t.client.SetMessageRead(ctx, t.id, *in.IsRead); err != nil {
			return nil, err
		}
		return ChangeOutput{Account: t.account, Success: true, Type: t.typ, Reference: t.ref, Changed: []string{"is_read"}}, nil
	case typeEvent:
		if err := refuseFields(t.typ, merge(contactOnly, map[string]bool{"is_read": in.IsRead != nil, "name": in.Name != ""})); err != nil {
			return nil, err
		}
		return s.updateEvent(ctx, t, in)
	case typeContact:
		if err := refuseFields(t.typ, merge(eventOnly, map[string]bool{"is_read": in.IsRead != nil, "name": in.Name != ""})); err != nil {
			return nil, err
		}
		return s.updateContact(ctx, t, in)
	case typeFolder:
		if err := refuseFields(t.typ, merge(eventOnly, contactOnly, map[string]bool{"is_read": in.IsRead != nil, "change_key": in.ChangeKey != ""})); err != nil {
			return nil, err
		}
		if err := requireString("name", in.Name); err != nil {
			return nil, err
		}
		if err := t.client.RenameMailFolder(ctx, t.id, in.Name); err != nil {
			return nil, err
		}
		return ChangeOutput{Account: t.account, Success: true, Type: t.typ, Reference: t.ref, Changed: []string{"name"}}, nil
	default:
		return nil, fmt.Errorf("a %s cannot be updated here", t.typ)
	}
}

func merge(sets ...map[string]bool) map[string]bool {
	out := map[string]bool{}
	for _, set := range sets {
		for name, value := range set {
			out[name] = out[name] || value
		}
	}
	return out
}

func (s *server) updateEvent(ctx context.Context, t target, in UpdateInput) (any, error) {
	location, err := loadTimezone(in.Timezone)
	if err != nil {
		return nil, err
	}
	event, changed := eventFromFields(in.EventFields, t.id, in.ChangeKey)
	if len(changed) == 0 {
		return nil, errors.New("update requires at least one event field to change: subject, start, end, location, body, is_all_day, required_attendees, optional_attendees, reminder_minutes_before_start, or recurrence")
	}
	// Read the event first so the caller learns how many attendees a change
	// notifies before the write happens.
	existing, err := t.client.GetEvent(ctx, t.id)
	if err != nil {
		return nil, fmt.Errorf("read event before updating: %w", err)
	}
	allOccurrences := in.AllOccurrences != nil && *in.AllOccurrences
	if err := validateAllOccurrences(existing, allOccurrences); err != nil {
		return nil, err
	}
	out := EventMutationOutput{Account: t.account, Changed: changed, Attendees: len(existing.RequiredAttendees) + len(existing.OptionalAttendees), AllOccurrences: allOccurrences}
	switch {
	case in.SendMeetingUpdates != nil && !*in.SendMeetingUpdates:
		out.MeetingUpdates = ews.MeetingUpdatesNone
	case in.SendMeetingUpdates != nil || out.Attendees > 0:
		out.MeetingUpdates = ews.MeetingUpdatesChanged
	default:
		out.MeetingUpdates = ews.MeetingUpdatesNone
	}
	id, err := t.client.UpdateEvent(ctx, event, ews.UpdateOptions{Fields: changed, MeetingUpdates: out.MeetingUpdates, AllOccurrences: allOccurrences})
	if err != nil {
		return nil, err
	}
	s.finishEventChange(ctx, t.client, &out, id, in.Timezone, location)
	return out, nil
}

// finishEventChange records the event's ref and returns the stored event so
// the caller can verify the change without a second call.
func (s *server) finishEventChange(ctx context.Context, client *ews.Client, out *EventMutationOutput, id, timezone string, location *time.Location) {
	out.ID, out.Success = id, true
	out.Reference = s.references.rememberObject("event", out.Account, id)
	if fresh, err := client.GetEvent(ctx, id); err == nil {
		summary := summarizeEvent(s.references, out.Account, fresh, timezone, location)
		out.Event = &summary
	}
}

func (s *server) updateContact(ctx context.Context, t target, in UpdateInput) (any, error) {
	if in.PhotoPath != "" && in.RemovePhoto {
		return nil, errors.New("photo_path and remove_photo contradict each other")
	}
	out := ChangeOutput{Account: t.account, Success: true, Type: t.typ, Reference: t.ref}
	if in.ContactFields.supplied() {
		// Only the supplied fields are written, so nothing else can be
		// blanked; an empty value clears that one field.
		contact := ews.Contact{ID: t.id, ChangeKey: in.ChangeKey}
		changed := in.ContactFields.apply(&contact)
		if in.DisplayName != nil && strings.TrimSpace(contact.DisplayName) == "" {
			return nil, errors.New("display_name cannot be cleared; a contact needs one")
		}
		if _, err := t.client.UpdateContact(ctx, contact, changed); err != nil {
			return nil, err
		}
		out.Changed = changed
	}
	switch {
	case in.PhotoPath != "":
		photo, err := readContactPhoto(in.PhotoPath)
		if err == nil {
			err = t.client.SetContactPhoto(ctx, t.id, photo)
		}
		if err != nil {
			return nil, partialError(out.Changed, "setting the photo", err)
		}
		out.Changed = append(out.Changed, "photo")
	case in.RemovePhoto:
		if err := t.client.DeleteContactPhoto(ctx, t.id); err != nil {
			return nil, partialError(out.Changed, "removing the photo", err)
		}
		out.Changed = append(out.Changed, "photo")
	}
	if len(out.Changed) == 0 {
		return nil, errors.New("update requires at least one contact field, photo_path, or remove_photo")
	}
	return out, nil
}

func partialError(changed []string, step string, err error) error {
	if len(changed) == 0 {
		return fmt.Errorf("%s failed: %w", step, err)
	}
	return fmt.Errorf("%s were saved, but %s failed: %w", strings.Join(changed, ", "), step, err)
}

func (s *server) delete(ctx context.Context, in DeleteInput) (any, error) {
	t, err := s.resolveTarget(in.Account, in.Ref, in.Type)
	if err != nil {
		return nil, err
	}
	if err := s.requireMutable(t.typ); err != nil {
		return nil, err
	}
	out := ChangeOutput{Account: t.account, Success: true, Type: t.typ}
	switch t.typ {
	case typeFolder:
		if err := refuseDeletingRuleTargets(ctx, t.client, t.id); err != nil {
			return nil, err
		}
		if err := t.client.DeleteMailFolder(ctx, t.id); err != nil {
			return nil, err
		}
		out.Note = "the folder and everything in it moved to Deleted Items"
		return out, nil
	case typeCalendar:
		if err := t.client.DeleteCalendar(ctx, t.id); err != nil {
			return nil, err
		}
		out.Note = "the calendar and its events moved to Deleted Items"
		return out, nil
	}
	where, err := s.itemLocation(ctx, t)
	if err != nil {
		return nil, err
	}
	switch where {
	case recoverableItems:
		return nil, fmt.Errorf("ref %q is already in Recoverable Items; Exchange purges it when the retention period ends, and this server does not purge items", t.ref)
	case deletedItems:
		if err := t.client.SoftDeleteItem(ctx, t.id); err != nil {
			return nil, err
		}
		out.Note = "removed from Deleted Items into Recoverable Items, without notifying anyone; exchange_search deleted=yes still finds it until the retention period ends"
		return out, nil
	}
	switch t.typ {
	case typeMail:
		err = t.client.DeleteMessage(ctx, t.id)
	case typeEvent:
		err = t.client.DeleteEvent(ctx, t.id)
		out.Note = "moved to Deleted Items; if this was a meeting you organized, its attendees were sent cancellations"
	case typeContact:
		err = t.client.DeleteContact(ctx, t.id)
	}
	if err != nil {
		return nil, err
	}
	if out.Note == "" {
		out.Note = "moved to Deleted Items"
	}
	return out, nil
}

func (s *server) move(ctx context.Context, in MoveInput) (any, error) {
	t, err := s.resolveTarget(in.Account, in.Ref, in.Type)
	if err != nil {
		return nil, err
	}
	if err := s.requireMutable(t.typ); err != nil {
		return nil, err
	}
	if err := requireString("destination", in.Destination); err != nil {
		return nil, err
	}
	destination, err := s.resolveFolderValue(t.account, in.Destination)
	if err != nil {
		return nil, err
	}
	out := ChangeOutput{Account: t.account, Success: true, Type: t.typ}
	var id string
	switch t.typ {
	case typeFolder, typeCalendar:
		if destination, err = t.client.ResolveMailFolder(ctx, destination); err != nil {
			return nil, err
		}
		if id, err = t.client.MoveMailFolder(ctx, t.id, destination); err != nil {
			return nil, err
		}
	default:
		if t.typ == typeMail {
			if destination, err = t.client.ResolveMailFolder(ctx, destination); err != nil {
				return nil, err
			}
		}
		where, err := s.itemLocation(ctx, t)
		if err != nil {
			return nil, err
		}
		if id, err = t.client.MoveItem(ctx, t.id, destination); err != nil {
			return nil, err
		}
		if where != "" {
			out.Note = "restored from " + strings.ReplaceAll(where, "_", " ") + " without notifying anyone"
		}
	}
	if id == "" {
		id = t.id
	}
	out.Reference = s.references.rememberObject(referenceKinds[t.typ], t.account, id)
	return out, nil
}

func (s *server) send(ctx context.Context, in SendInput) (SendOutput, error) {
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == "" {
		mode = ews.ComposeNew
		if strings.TrimSpace(in.Ref) != "" {
			mode = ews.ComposeReply
		}
	}
	if strings.TrimSpace(in.Body) == "" && mode != ews.ComposeForward {
		return SendOutput{}, errors.New("body is required")
	}
	compose := ews.Compose{Mode: mode, To: in.To, CC: in.CC, Subject: in.Subject, Body: in.Body, Draft: in.Draft}
	var client *ews.Client
	var account string
	switch mode {
	case ews.ComposeNew:
		if in.Ref != "" {
			return SendOutput{}, errors.New("ref is only used by reply, reply_all, and forward; a new message has none")
		}
		if len(in.To) == 0 || strings.TrimSpace(in.Subject) == "" {
			return SendOutput{}, errors.New("a new message requires to and subject")
		}
		var err error
		if client, account, err = clientFor(s.clients, s.defaultAccount, in.Account); err != nil {
			return SendOutput{}, err
		}
	case ews.ComposeReply, ews.ComposeReplyAll, ews.ComposeForward:
		if strings.TrimSpace(in.Ref) == "" {
			return SendOutput{}, fmt.Errorf("%s requires ref, the message it answers", mode)
		}
		if in.Subject != "" {
			return SendOutput{}, fmt.Errorf("subject is not used by %s, which takes RE: or FW: and the original subject; leave it out", mode)
		}
		if mode == ews.ComposeForward && len(in.To) == 0 {
			return SendOutput{}, errors.New("forward requires to")
		}
		t, err := s.resolveTarget(in.Account, in.Ref, "")
		if err != nil {
			return SendOutput{}, err
		}
		if t.typ != typeMail {
			return SendOutput{}, fmt.Errorf("ref %q is a %s; %s answers a message", in.Ref, t.typ, mode)
		}
		client, account, compose.ReferenceID = t.client, t.account, t.id
	default:
		return SendOutput{}, errors.New("mode must be new, reply, reply_all, or forward")
	}
	maxImageSide := 0
	if in.ScaleImages || in.MaxImagePx != 0 {
		if len(in.Attachments) == 0 {
			return SendOutput{}, errors.New("scale_images and max_image_px are only used with attachments; leave them out")
		}
		maxImageSide = imagescale.DefaultMaxSide
		if in.MaxImagePx != 0 {
			if in.MaxImagePx < imagescale.MinMaxSide || in.MaxImagePx > imagescale.MaxMaxSide {
				return SendOutput{}, fmt.Errorf("max_image_px must be from %d to %d", imagescale.MinMaxSide, imagescale.MaxMaxSide)
			}
			maxImageSide = in.MaxImagePx
		}
	}
	attachments, scaling, err := readMailAttachments(in.Attachments, maxImageSide)
	if err != nil {
		return SendOutput{}, err
	}
	compose.Attachments = attachments
	id, err := client.ComposeMail(ctx, compose)
	if err != nil {
		return SendOutput{}, err
	}
	out := SendOutput{Account: account, Success: true, Mode: mode, Sent: !in.Draft, AttachmentCount: len(attachments), Images: scaling}
	if id != "" {
		out.Reference = s.references.rememberObject("message", account, id)
	}
	if in.Draft {
		out.Note = "saved in Drafts, not sent; the user can review and send it, or exchange_delete removes it"
	}
	return out, nil
}

func (s *server) respond(ctx context.Context, in RespondInput) (ChangeOutput, error) {
	switch strings.TrimSpace(in.Response) {
	case "accept", "tentative", "decline":
	default:
		return ChangeOutput{}, errors.New("response must be accept, tentative, or decline")
	}
	t, err := s.resolveTarget(in.Account, in.Ref, "")
	if err != nil {
		return ChangeOutput{}, err
	}
	if t.typ != typeEvent && t.typ != typeMail {
		return ChangeOutput{}, fmt.Errorf("ref %q is a %s; respond takes an event or a meeting invitation message", in.Ref, t.typ)
	}
	if err := s.requireMutable(typeEvent); err != nil {
		return ChangeOutput{}, err
	}
	if err := t.client.RespondToInvitation(ctx, t.id, strings.TrimSpace(in.Response)); err != nil {
		return ChangeOutput{}, err
	}
	return ChangeOutput{Account: t.account, Success: true, Type: t.typ, Reference: t.ref, Changed: []string{"response"}}, nil
}
