package ews

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// CreateMailFolder creates a mail folder under parent, a canonical folder
// name or opaque folder ID; an empty parent means the top of the mailbox.
func (c *Client) CreateMailFolder(ctx context.Context, parent, name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", errors.New("a folder name is required")
	}
	parentXML, err := mailFolderXML(parent, "msgfolderroot")
	if err != nil {
		return "", err
	}
	body := `<m:CreateFolder><m:ParentFolderId>` + parentXML + `</m:ParentFolderId><m:Folders><t:Folder>` +
		`<t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>` + escape(name) + `</t:DisplayName></t:Folder></m:Folders></m:CreateFolder>`
	return c.folderMutation(ctx, "CreateFolder", body, true)
}

// RenameMailFolder changes a folder's display name.
func (c *Client) RenameMailFolder(ctx context.Context, id, name string) error {
	if err := requireCustomFolder(id); err != nil {
		return err
	}
	if strings.TrimSpace(name) == "" {
		return errors.New("a folder name is required")
	}
	body := `<m:UpdateFolder><m:FolderChanges><t:FolderChange><t:FolderId Id="` + escape(id) + `"/><t:Updates>` +
		`<t:SetFolderField><t:FieldURI FieldURI="folder:DisplayName"/><t:Folder><t:DisplayName>` + escape(name) +
		`</t:DisplayName></t:Folder></t:SetFolderField></t:Updates></t:FolderChange></m:FolderChanges></m:UpdateFolder>`
	_, err := c.folderMutation(ctx, "UpdateFolder", body, false)
	return err
}

// MoveMailFolder moves a folder, with its contents and subfolders, under
// destination. Exchange keeps the folder ID, so rules targeting it still work.
func (c *Client) MoveMailFolder(ctx context.Context, id, destination string) (string, error) {
	if err := requireCustomFolder(id); err != nil {
		return "", err
	}
	if strings.TrimSpace(destination) == "" {
		return "", errors.New("a destination folder is required")
	}
	target, err := mailFolderXML(destination, "")
	if err != nil {
		return "", err
	}
	body := `<m:MoveFolder><m:ToFolderId>` + target + `</m:ToFolderId><m:FolderIds><t:FolderId Id="` + escape(id) + `"/></m:FolderIds></m:MoveFolder>`
	moved, err := c.folderMutation(ctx, "MoveFolder", body, false)
	if moved == "" {
		moved = id
	}
	return moved, err
}

// DeleteMailFolder moves a folder, with its contents and subfolders, to
// Deleted Items, where it can still be recovered.
func (c *Client) DeleteMailFolder(ctx context.Context, id string) error {
	if err := requireCustomFolder(id); err != nil {
		return err
	}
	body := `<m:DeleteFolder DeleteType="MoveToDeletedItems"><m:FolderIds><t:FolderId Id="` + escape(id) + `"/></m:FolderIds></m:DeleteFolder>`
	_, err := c.folderMutation(ctx, "DeleteFolder", body, false)
	return err
}

// FolderSubtreeIDs returns id and the IDs of all folders below it.
func (c *Client) FolderSubtreeIDs(ctx context.Context, id string) ([]string, error) {
	ids := []string{id}
	for offset := 0; ; {
		folders, more, err := c.ListFolders(ctx, ListFolderOptions{Parent: id, Recursive: true, Limit: maximumFolderLimit, Offset: offset})
		if err != nil {
			return nil, err
		}
		for _, folder := range folders {
			ids = append(ids, folder.ID)
		}
		if !more || len(folders) == 0 {
			return ids, nil
		}
		offset += len(folders)
	}
}

func requireCustomFolder(id string) error {
	switch {
	case strings.TrimSpace(id) == "":
		return errors.New("a folder is required")
	case IsDistinguishedMailFolder(id):
		return fmt.Errorf("%s is a built-in Exchange folder and cannot be renamed, moved, or deleted", strings.ToLower(id))
	case !isOpaqueEWSID(id):
		return fmt.Errorf("folder %q must be a folder_ref from the folders action", id)
	}
	return nil
}

// folderMutation sends a folder operation and returns the folder ID the
// response reports, if any. requireID makes a missing ID an error.
func (c *Client) folderMutation(ctx context.Context, action, body string, requireID bool) (string, error) {
	var result folderMutationEnvelope
	if err := c.do(ctx, action, body, &result); err != nil {
		return "", err
	}
	messages := result.Body.Response.ResponseMessages.Messages
	if len(messages) != 1 {
		return "", fmt.Errorf("exchange answered %s with %d response messages", action, len(messages))
	}
	message := messages[0]
	if err := responseError(message.ResponseClass, message.ResponseCode, message.MessageText); err != nil {
		return "", err
	}
	id := ""
	if len(message.Folders.Items) > 0 {
		id = message.Folders.Items[0].FolderID.ID
	}
	if requireID && id == "" {
		return "", fmt.Errorf("exchange did not return the folder ID for %s", action)
	}
	return id, nil
}

// folderMutationEnvelope decodes CreateFolder, UpdateFolder, MoveFolder, and
// DeleteFolder responses, which differ only in element names.
type folderMutationEnvelope struct {
	Body struct {
		Response struct {
			ResponseMessages struct {
				Messages []struct {
					ResponseClass string `xml:"ResponseClass,attr"`
					MessageText   string `xml:"MessageText"`
					ResponseCode  string `xml:"ResponseCode"`
					Folders       struct {
						Items []struct {
							FolderID struct {
								ID string `xml:"Id,attr"`
							} `xml:"FolderId"`
						} `xml:",any"`
					} `xml:"Folders"`
				} `xml:",any"`
			} `xml:"ResponseMessages"`
		} `xml:",any"`
	} `xml:"Body"`
}
