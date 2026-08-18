package ews

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

type CalendarEvent struct {
	ID                string   `json:"id"`
	ChangeKey         string   `json:"change_key,omitempty"`
	Subject           string   `json:"subject"`
	Start             string   `json:"start"`
	End               string   `json:"end"`
	Location          string   `json:"location,omitempty"`
	Body              string   `json:"body,omitempty"`
	Organizer         string   `json:"organizer,omitempty"`
	RequiredAttendees []string `json:"required_attendees,omitempty"`
	OptionalAttendees []string `json:"optional_attendees,omitempty"`
	IsAllDay          bool     `json:"is_all_day"`
	ReminderIsSet     bool     `json:"reminder_is_set"`
	ReminderMinutes   int      `json:"reminder_minutes_before_start,omitempty"`
	ReminderSpecified bool     `json:"-"`
}

type CalendarFolder struct {
	ID        string `json:"id"`
	ChangeKey string `json:"change_key,omitempty"`
	Name      string `json:"name"`
	Primary   bool   `json:"primary"`
	Deleted   bool   `json:"deleted"`
}

func (c *Client) ListCalendars(ctx context.Context, includeDeleted bool) ([]CalendarFolder, error) {
	primary, err := c.getPrimaryCalendar(ctx)
	if err != nil {
		return nil, err
	}
	all, err := c.findCalendars(ctx, "msgfolderroot")
	if err != nil {
		return nil, err
	}
	deleted, err := c.findCalendars(ctx, "deleteditems")
	if err != nil {
		return nil, err
	}
	deletedIDs := make(map[string]bool, len(deleted))
	for _, folder := range deleted {
		deletedIDs[folder.ID] = true
	}
	out := make([]CalendarFolder, 0, len(all))
	for _, folder := range all {
		folder.Primary = folder.ID == primary.ID
		folder.Deleted = deletedIDs[folder.ID]
		if !folder.Deleted || includeDeleted {
			out = append(out, folder)
		}
	}
	return out, nil
}

func (c *Client) findCalendars(ctx context.Context, parent string) ([]CalendarFolder, error) {
	body := `<m:FindFolder Traversal="Deep"><m:FolderShape><t:BaseShape>Default</t:BaseShape><t:AdditionalProperties><t:FieldURI FieldURI="folder:FolderClass"/></t:AdditionalProperties></m:FolderShape><m:ParentFolderIds>` + folderXML(parent, parent) + `</m:ParentFolderIds></m:FindFolder>`
	var result findCalendarsEnvelope
	if err := c.do(ctx, "FindFolder", body, &result); err != nil {
		return nil, err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return nil, err
	}
	out := make([]CalendarFolder, 0, len(rm.RootFolder.Folders.Calendars))
	for _, f := range rm.RootFolder.Folders.Calendars {
		out = append(out, CalendarFolder{ID: f.ID.ID, ChangeKey: f.ID.ChangeKey, Name: f.Name})
	}
	return out, nil
}

func (c *Client) getPrimaryCalendar(ctx context.Context) (CalendarFolder, error) {
	body := `<m:GetFolder><m:FolderShape><t:BaseShape>Default</t:BaseShape></m:FolderShape><m:FolderIds><t:DistinguishedFolderId Id="calendar"/></m:FolderIds></m:GetFolder>`
	var result getCalendarFolderEnvelope
	if err := c.do(ctx, "GetFolder", body, &result); err != nil {
		return CalendarFolder{}, err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return CalendarFolder{}, err
	}
	if len(rm.Folders.Calendars) == 0 {
		return CalendarFolder{}, errors.New("primary calendar not found")
	}
	f := rm.Folders.Calendars[0]
	return CalendarFolder{ID: f.ID.ID, ChangeKey: f.ID.ChangeKey, Name: f.Name, Primary: true}, nil
}

func (c *Client) SearchEvents(ctx context.Context, calendarID, start, end string, limit int) ([]CalendarEvent, error) {
	if start == "" || end == "" {
		return nil, errors.New("start and end are required")
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	body := `<m:FindItem Traversal="Shallow"><m:ItemShape><t:BaseShape>AllProperties</t:BaseShape><t:BodyType>Text</t:BodyType></m:ItemShape>` +
		`<m:CalendarView MaxEntriesReturned="` + strconv.Itoa(limit) + `" StartDate="` + escape(start) + `" EndDate="` + escape(end) + `"/><m:ParentFolderIds>` + folderXML(calendarID, "calendar") + `</m:ParentFolderIds></m:FindItem>`
	var result calendarItemsEnvelope
	if err := c.do(ctx, "FindItem", body, &result); err != nil {
		return nil, err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return nil, err
	}
	return convertEvents(rm.RootFolder.Items.Events), nil
}

func (c *Client) GetEvent(ctx context.Context, id string) (CalendarEvent, error) {
	body := `<m:GetItem><m:ItemShape><t:BaseShape>AllProperties</t:BaseShape><t:BodyType>Text</t:BodyType></m:ItemShape><m:ItemIds><t:ItemId Id="` + escape(id) + `"/></m:ItemIds></m:GetItem>`
	var result getCalendarItemEnvelope
	if err := c.do(ctx, "GetItem", body, &result); err != nil {
		return CalendarEvent{}, err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return CalendarEvent{}, err
	}
	events := convertEvents(rm.Items.Events)
	if len(events) == 0 {
		return CalendarEvent{}, errors.New("event not found")
	}
	return events[0], nil
}

func (c *Client) CreateEvent(ctx context.Context, e CalendarEvent) (string, error) {
	if e.Subject == "" || e.Start == "" || e.End == "" {
		return "", errors.New("subject, start, and end are required")
	}
	send := "SendToNone"
	if len(e.RequiredAttendees)+len(e.OptionalAttendees) > 0 {
		send = "SendToAllAndSaveCopy"
	}
	body := `<m:CreateItem SendMeetingInvitations="` + send + `"><m:Items><t:CalendarItem>` + eventFieldsXML(e) + `</t:CalendarItem></m:Items></m:CreateItem>`
	var result createCalendarItemEnvelope
	if err := c.do(ctx, "CreateItem", body, &result); err != nil {
		return "", err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return "", err
	}
	if len(rm.Items.Events) > 0 {
		return rm.Items.Events[0].ID.ID, nil
	}
	return "", nil
}

func (c *Client) UpdateEvent(ctx context.Context, e CalendarEvent) (string, error) {
	if e.ID == "" {
		return "", errors.New("event ID is required")
	}
	changeKey := ""
	if e.ChangeKey != "" {
		changeKey = ` ChangeKey="` + escape(e.ChangeKey) + `"`
	}
	fields := []struct{ uri, name, value string }{{"item:Subject", "Subject", e.Subject}, {"calendar:Start", "Start", e.Start}, {"calendar:End", "End", e.End}, {"calendar:Location", "Location", e.Location}}
	var updates strings.Builder
	for _, f := range fields {
		updates.WriteString(`<t:SetItemField><t:FieldURI FieldURI="` + f.uri + `"/><t:CalendarItem><t:` + f.name + `>` + escape(f.value) + `</t:` + f.name + `></t:CalendarItem></t:SetItemField>`)
	}
	updates.WriteString(`<t:SetItemField><t:FieldURI FieldURI="item:Body"/><t:CalendarItem><t:Body BodyType="Text">` + escape(e.Body) + `</t:Body></t:CalendarItem></t:SetItemField>`)
	if e.ReminderSpecified {
		updates.WriteString(`<t:SetItemField><t:FieldURI FieldURI="item:ReminderIsSet"/><t:CalendarItem><t:ReminderIsSet>` + fmt.Sprintf("%t", e.ReminderMinutes > 0) + `</t:ReminderIsSet></t:CalendarItem></t:SetItemField>`)
		if e.ReminderMinutes > 0 {
			updates.WriteString(`<t:SetItemField><t:FieldURI FieldURI="item:ReminderMinutesBeforeStart"/><t:CalendarItem><t:ReminderMinutesBeforeStart>` + strconv.Itoa(e.ReminderMinutes) + `</t:ReminderMinutesBeforeStart></t:CalendarItem></t:SetItemField>`)
		}
	}
	body := `<m:UpdateItem ConflictResolution="AutoResolve" SendMeetingInvitationsOrCancellations="SendToChangedAndSaveCopy"><m:ItemChanges><t:ItemChange><t:ItemId Id="` + escape(e.ID) + `"` + changeKey + `/><t:Updates>` + updates.String() + `</t:Updates></t:ItemChange></m:ItemChanges></m:UpdateItem>`
	var result updateCalendarItemEnvelope
	if err := c.do(ctx, "UpdateItem", body, &result); err != nil {
		return "", err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return "", err
	}
	if len(rm.Items.Events) > 0 {
		return rm.Items.Events[0].ID.ID, nil
	}
	return e.ID, nil
}

func (c *Client) DeleteEvent(ctx context.Context, id string) error {
	return c.deleteCalendarItem(ctx, id, "SendToAllAndSaveCopy")
}

func (c *Client) MoveEvent(ctx context.Context, id, calendarID string) (string, error) {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(calendarID) == "" {
		return "", errors.New("event ID and destination calendar are required")
	}
	body := `<m:MoveItem><m:ToFolderId>` + folderXML(calendarID, "calendar") + `</m:ToFolderId><m:ItemIds><t:ItemId Id="` + escape(id) + `"/></m:ItemIds></m:MoveItem>`
	var result moveCalendarItemEnvelope
	if err := c.do(ctx, "MoveItem", body, &result); err != nil {
		return "", err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return "", err
	}
	if len(rm.Items.Events) == 0 {
		return "", nil
	}
	return rm.Items.Events[0].ID.ID, nil
}

func (c *Client) CreateCalendar(ctx context.Context, name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", errors.New("calendar name is required")
	}
	body := `<m:CreateFolder><m:ParentFolderId><t:DistinguishedFolderId Id="msgfolderroot"/></m:ParentFolderId><m:Folders><t:CalendarFolder><t:DisplayName>` + escape(name) + `</t:DisplayName></t:CalendarFolder></m:Folders></m:CreateFolder>`
	var result createCalendarFolderEnvelope
	if err := c.do(ctx, "CreateFolder", body, &result); err != nil {
		return "", err
	}
	rm := result.Body.Response.ResponseMessages.Message
	if err := responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText); err != nil {
		return "", err
	}
	if len(rm.Folders.Calendars) == 0 {
		return "", nil
	}
	return rm.Folders.Calendars[0].ID.ID, nil
}

func (c *Client) DeleteCalendar(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" || id == "calendar" {
		return errors.New("a non-default calendar folder ID is required")
	}
	body := `<m:DeleteFolder DeleteType="MoveToDeletedItems"><m:FolderIds><t:FolderId Id="` + escape(id) + `"/></m:FolderIds></m:DeleteFolder>`
	var result deleteCalendarFolderEnvelope
	if err := c.do(ctx, "DeleteFolder", body, &result); err != nil {
		return err
	}
	rm := result.Body.Response.ResponseMessages.Message
	return responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText)
}
func (c *Client) deleteCalendarItem(ctx context.Context, id, send string) error {
	if id == "" {
		return errors.New("event ID is required")
	}
	body := `<m:DeleteItem DeleteType="MoveToDeletedItems" SendMeetingCancellations="` + send + `"><m:ItemIds><t:ItemId Id="` + escape(id) + `"/></m:ItemIds></m:DeleteItem>`
	var result deleteItemEnvelope
	if err := c.do(ctx, "DeleteItem", body, &result); err != nil {
		return err
	}
	rm := result.Body.Response.ResponseMessages.Message
	return responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText)
}

func (c *Client) RespondToInvitation(ctx context.Context, id, response string) error {
	types := map[string]string{"accept": "AcceptItem", "tentative": "TentativelyAcceptItem", "decline": "DeclineItem"}
	typ, ok := types[response]
	if !ok {
		return fmt.Errorf("response must be accept, tentative, or decline")
	}
	body := `<m:CreateItem MessageDisposition="SendAndSaveCopy"><m:Items><t:` + typ + `><t:ReferenceItemId Id="` + escape(id) + `"/></t:` + typ + `></m:Items></m:CreateItem>`
	var result createCalendarItemEnvelope
	if err := c.do(ctx, "CreateItem", body, &result); err != nil {
		return err
	}
	rm := result.Body.Response.ResponseMessages.Message
	return responseError(rm.ResponseClass, rm.ResponseCode, rm.MessageText)
}

func eventFieldsXML(e CalendarEvent) string {
	reminder := `<t:ReminderIsSet>false</t:ReminderIsSet>`
	if e.ReminderSpecified && e.ReminderMinutes > 0 {
		reminder = `<t:ReminderIsSet>true</t:ReminderIsSet><t:ReminderMinutesBeforeStart>` + strconv.Itoa(e.ReminderMinutes) + `</t:ReminderMinutesBeforeStart>`
	}
	return `<t:Subject>` + escape(e.Subject) + `</t:Subject><t:Body BodyType="Text">` + escape(e.Body) + `</t:Body>` + reminder + `<t:Start>` + escape(e.Start) + `</t:Start><t:End>` + escape(e.End) + `</t:End><t:IsAllDayEvent>` + fmt.Sprintf("%t", e.IsAllDay) + `</t:IsAllDayEvent><t:Location>` + escape(e.Location) + `</t:Location>` + attendeesXML("RequiredAttendees", e.RequiredAttendees) + attendeesXML("OptionalAttendees", e.OptionalAttendees)
}
func attendeesXML(kind string, values []string) string {
	if len(values) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<t:" + kind + ">")
	for _, v := range values {
		b.WriteString("<t:Attendee><t:Mailbox><t:EmailAddress>" + escape(v) + "</t:EmailAddress></t:Mailbox></t:Attendee>")
	}
	b.WriteString("</t:" + kind + ">")
	return b.String()
}

type calendarEventXML struct {
	ID struct {
		ID        string `xml:"Id,attr"`
		ChangeKey string `xml:"ChangeKey,attr"`
	} `xml:"ItemId"`
	Subject  string `xml:"Subject"`
	Start    string `xml:"Start"`
	End      string `xml:"End"`
	Location string `xml:"Location"`
	Body     struct {
		Value string `xml:",chardata"`
	} `xml:"Body"`
	Organizer struct {
		Mailbox struct {
			Name  string `xml:"Name"`
			Email string `xml:"EmailAddress"`
		} `xml:"Mailbox"`
	} `xml:"Organizer"`
	Required        []attendeeXML `xml:"RequiredAttendees>Attendee"`
	Optional        []attendeeXML `xml:"OptionalAttendees>Attendee"`
	IsAllDay        bool          `xml:"IsAllDayEvent"`
	ReminderIsSet   bool          `xml:"ReminderIsSet"`
	ReminderMinutes int           `xml:"ReminderMinutesBeforeStart"`
}
type attendeeXML struct {
	Mailbox struct {
		Name  string `xml:"Name"`
		Email string `xml:"EmailAddress"`
	} `xml:"Mailbox"`
}

func convertEvents(items []calendarEventXML) []CalendarEvent {
	out := make([]CalendarEvent, 0, len(items))
	for _, x := range items {
		e := CalendarEvent{ID: x.ID.ID, ChangeKey: x.ID.ChangeKey, Subject: x.Subject, Start: x.Start, End: x.End, Location: x.Location, Body: x.Body.Value, IsAllDay: x.IsAllDay, ReminderIsSet: x.ReminderIsSet, ReminderMinutes: x.ReminderMinutes}
		e.Organizer = x.Organizer.Mailbox.Email
		if x.Organizer.Mailbox.Name != "" {
			e.Organizer = x.Organizer.Mailbox.Name + " <" + e.Organizer + ">"
		}
		for _, a := range x.Required {
			e.RequiredAttendees = append(e.RequiredAttendees, a.Mailbox.Email)
		}
		for _, a := range x.Optional {
			e.OptionalAttendees = append(e.OptionalAttendees, a.Mailbox.Email)
		}
		out = append(out, e)
	}
	return out
}

type calendarResponse struct {
	ResponseClass string `xml:"ResponseClass,attr"`
	MessageText   string `xml:"MessageText"`
	ResponseCode  string `xml:"ResponseCode"`
	RootFolder    struct {
		Items struct {
			Events []calendarEventXML `xml:"CalendarItem"`
		} `xml:"Items"`
	} `xml:"RootFolder"`
	Items struct {
		Events []calendarEventXML `xml:"CalendarItem"`
	} `xml:"Items"`
}
type calendarItemsEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message calendarResponse `xml:"FindItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"FindItemResponse"`
	} `xml:"Body"`
}
type getCalendarItemEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message calendarResponse `xml:"GetItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"GetItemResponse"`
	} `xml:"Body"`
}
type createCalendarItemEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message calendarResponse `xml:"CreateItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"CreateItemResponse"`
	} `xml:"Body"`
}
type updateCalendarItemEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message calendarResponse `xml:"UpdateItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"UpdateItemResponse"`
	} `xml:"Body"`
}
type moveCalendarItemEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message calendarResponse `xml:"MoveItemResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"MoveItemResponse"`
	} `xml:"Body"`
}
type calendarFolderResponse struct {
	ResponseClass string `xml:"ResponseClass,attr"`
	MessageText   string `xml:"MessageText"`
	ResponseCode  string `xml:"ResponseCode"`
	Folders       struct {
		Calendars []struct {
			ID struct {
				ID        string `xml:"Id,attr"`
				ChangeKey string `xml:"ChangeKey,attr"`
			} `xml:"FolderId"`
			Name string `xml:"DisplayName"`
		} `xml:"CalendarFolder"`
	} `xml:"Folders"`
}
type createCalendarFolderEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message calendarFolderResponse `xml:"CreateFolderResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"CreateFolderResponse"`
	} `xml:"Body"`
}
type deleteCalendarFolderEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message calendarFolderResponse `xml:"DeleteFolderResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"DeleteFolderResponse"`
	} `xml:"Body"`
}
type findCalendarsEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message struct {
					ResponseClass string `xml:"ResponseClass,attr"`
					MessageText   string `xml:"MessageText"`
					ResponseCode  string `xml:"ResponseCode"`
					RootFolder    struct {
						Folders struct {
							Calendars []struct {
								ID struct {
									ID        string `xml:"Id,attr"`
									ChangeKey string `xml:"ChangeKey,attr"`
								} `xml:"FolderId"`
								Name string `xml:"DisplayName"`
							} `xml:"CalendarFolder"`
						} `xml:"Folders"`
					} `xml:"RootFolder"`
				} `xml:"FindFolderResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"FindFolderResponse"`
	} `xml:"Body"`
}
type getCalendarFolderEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Message calendarFolderResponse `xml:"GetFolderResponseMessage"`
			} `xml:"ResponseMessages"`
		} `xml:"GetFolderResponse"`
	} `xml:"Body"`
}
