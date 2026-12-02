// Package ai registers `tmuxatlas ai`, the account launcher for the Claude
// Code, Codex and Antigravity CLIs (see pkg/aiaccounts).
package ai

import (
	"context"
	"os"

	"github.com/urfave/cli/v3"

	"github.com/LosFurina/tmuxatlas/pkg/aiaccounts"
	"github.com/LosFurina/tmuxatlas/pkg/common"
)

func init() {
	common.RegisterCommand(&cli.Command{
		Name:            "ai",
		Usage:           "Comptes Claude Code, Codex et Antigravity nommés (lanceur ai-accounts)",
		SkipFlagParsing: true,
		Action: func(ctx context.Context, c *cli.Command) error {
			if code := aiaccounts.Main(c.Args().Slice()); code != 0 {
				os.Exit(code)
			}
			return nil
		},
	})
}
