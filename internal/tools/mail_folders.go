package tools

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"example.com/exchange-mcp/internal/ews"
)

var folderActions = []string{"create_folder", "rename_folder", "move_folder", "delete_folder"}

type FolderMutationOutput struct {
	Account     string `json:"account"`
	Success     bool   `json:"success"`
	Reference   string `json:"folder_ref,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
}

// mailFolderAction runs a folder mutation. Folders are named by folder_ref
// or, for a parent or destination, by a canonical name such as inbox.
func mailFolderAction(ctx context.Context, client *ews.Client, references *referenceStore, account string, in ExchangeMailInput) (FolderMutationOutput, error) {
	out := FolderMutationOutput{Account: account}
	if in.Action == "create_folder" {
		if err := requireString("name", in.Name); err != nil {
			return out, err
		}
		parent, err := resolveFolderReference(references, account, strings.TrimSpace(in.Parent))
		if err != nil {
			return out, err
		}
		id, err := client.CreateMailFolder(ctx, parent, in.Name)
		if err != nil {
			return out, err
		}
		out.Success, out.Reference, out.DisplayName = true, references.rememberObject("folder", account, id), in.Name
		return out, nil
	}

	if err := requireString("folder", in.Folder); err != nil {
		return out, err
	}
	id, err := resolveFolderReference(references, account, strings.TrimSpace(in.Folder))
	if err != nil {
		return out, err
	}
	switch in.Action {
	case "rename_folder":
		if err := requireString("name", in.Name); err != nil {
			return out, err
		}
		if err := client.RenameMailFolder(ctx, id, in.Name); err != nil {
			return out, err
		}
		out.DisplayName = in.Name
	case "move_folder":
		if err := requireString("destination", in.Destination); err != nil {
			return out, err
		}
		destination, err := resolveFolderReference(references, account, strings.TrimSpace(in.Destination))
		if err != nil {
			return out, err
		}
		if id, err = client.MoveMailFolder(ctx, id, destination); err != nil {
			return out, err
		}
	case "delete_folder":
		if err := refuseDeletingRuleTargets(ctx, client, id); err != nil {
			return out, err
		}
		if err := client.DeleteMailFolder(ctx, id); err != nil {
			return out, err
		}
	}
	out.Success, out.Reference = true, references.rememberObject("folder", account, id)
	return out, nil
}

// refuseDeletingRuleTargets stops a delete that would leave an Inbox rule
// filing mail into Deleted Items: Exchange keeps the folder IDs of a deleted
// subtree, so the rule keeps moving new mail into the deleted folder.
func refuseDeletingRuleTargets(ctx context.Context, client *ews.Client, id string) error {
	rules, err := client.GetInboxRules(ctx)
	if err != nil {
		return fmt.Errorf("checking Inbox rules before deleting the folder failed, so nothing was deleted: %w", err)
	}
	targets := map[string][]string{}
	for _, rule := range rules.Rules {
		for _, folder := range ruleFolders(&rule) {
			targets[folder.Folder] = append(targets[folder.Folder], rule.DisplayName)
		}
	}
	if len(targets) == 0 {
		return nil
	}
	subtree, err := client.FolderSubtreeIDs(ctx, id)
	if err != nil {
		return fmt.Errorf("listing the folder's subfolders failed, so nothing was deleted: %w", err)
	}
	var blocking []string
	for _, folder := range subtree {
		for _, name := range targets[folder] {
			if !slices.Contains(blocking, name) {
				blocking = append(blocking, name)
			}
		}
	}
	if len(blocking) == 0 {
		return nil
	}
	return fmt.Errorf("nothing was deleted: Inbox rules file mail into this folder or one of its subfolders (%s). Deleting it would keep those rules moving new mail into Deleted Items; change or delete the rules with exchange_rules first, then delete the folder", strings.Join(quoted(blocking), ", "))
}

func quoted(values []string) []string {
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = fmt.Sprintf("%q", value)
	}
	return out
}
