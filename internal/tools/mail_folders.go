package tools

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"example.com/exchange-mcp/internal/ews"
)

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
