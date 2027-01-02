// Copyright (c) 2026 Lingtong
// SPDX-License-Identifier: MIT

package template

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lingtong/cli/internal/client"
	"github.com/lingtong/cli/internal/cmdutil"
	lterrors "github.com/lingtong/cli/internal/errors"
	"github.com/lingtong/cli/internal/output"
	tpl "github.com/lingtong/cli/internal/template"
	"github.com/spf13/cobra"
)

// NewCmdTemplate creates the declarative application template command group.
func NewCmdTemplate(f *cmdutil.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "template",
		Short: "Validate, plan, install, inspect, and uninstall declarative app templates",
		Long: `Manage lingtong-app-blueprint/1 declarative application templates.

Typical workflow:
  1. lingtong-cli template validate --dir ./template-src [--params ./params.json]
  2. lingtong-cli template plan --dir ./template-src --instance default --out ./plan.json
  3. lingtong-cli template install --plan ./plan.json --confirm
  4. lingtong-cli template status --state-file <state.json> --verify-remote
  5. lingtong-cli template purge-demo --state-file <state.json> --confirm

NOTE: Page installation strictly enforces draft_only and never calls POST /page/publish.`,
	}

	cmd.AddCommand(newCmdTemplateValidate(f))
	cmd.AddCommand(newCmdTemplatePlan(f))
	cmd.AddCommand(newCmdTemplateInstall(f))
	cmd.AddCommand(newCmdTemplateStatus(f))
	cmd.AddCommand(newCmdTemplateUninstall(f))
	cmd.AddCommand(newCmdTemplatePurgeDemo(f))

	cmd.PersistentFlags().String("format", "json", "Output format: json, table, pretty")
	return cmd
}

func newCmdTemplateValidate(f *cmdutil.Factory) *cobra.Command {
	var dir, paramsFile string
	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Validate blueprint, schemas, placeholders, demo data, and page security offline",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmdutil.RequireFlag(dir != "", "dir"); err != nil {
				return err
			}
			report, _, _, err := tpl.ValidateDir(dir, paramsFile)
			if err != nil {
				return lterrors.NewValidationError(lterrors.SubtypeInvalidArgument, "%s", err.Error()).WithCause(err)
			}
			format := output.Format(cmd.Flag("format").Value.String())
			if err := f.NewWriter(format, "template.validate").Write(report); err != nil {
				return err
			}
			if !report.OK {
				return lterrors.NewValidationError(lterrors.SubtypeInvalidArgument, "template validation failed with %d issue(s)", len(report.Issues))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "Template directory containing blueprint.json or content/blueprint.json (required)")
	cmd.Flags().StringVar(&paramsFile, "params", "", "Optional JSON file with parameter overrides")
	_ = cmd.MarkFlagRequired("dir")
	return cmd
}

func newCmdTemplatePlan(f *cmdutil.Factory) *cobra.Command {
	var dir, instance, paramsFile, stateFile, outFile string
	var appID, tableQuota int
	cmd := &cobra.Command{
		Use:   "plan",
		Short: "Generate a read-only dry-run installation plan with table quota pre-check",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmdutil.RequireFlag(dir != "", "dir"); err != nil {
				return err
			}
			if err := cmdutil.RequireFlag(instance != "", "instance"); err != nil {
				return err
			}
			if err := cmdutil.RequireHostConfigured(f.Config.Host); err != nil {
				return err
			}
			c := client.NewClient(f.Config.Host, f.Config.Token)
			api := tpl.NewClientAPI(c)
			plan, err := tpl.BuildPlan(api, tpl.PlanOptions{
				Dir:          dir,
				Host:         f.Config.Host,
				AppID:        appID,
				InstanceSlug: instance,
				ParamsFile:   paramsFile,
				StateFile:    stateFile,
				TableQuota:   tableQuota,
			})
			if plan != nil && outFile != "" {
				if writeErr := writeJSONFile(outFile, plan, 0600); writeErr != nil {
					return writeErr
				}
			}
			if err != nil {
				return lterrors.NewValidationError(lterrors.SubtypeInvalidArgument, "%s", err.Error()).WithCause(err)
			}
			format := output.Format(cmd.Flag("format").Value.String())
			return f.NewWriter(format, "template.plan").Write(plan)
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "Template directory (required)")
	cmd.Flags().IntVar(&appID, "app-id", 0, "Target multi-table appId (auto-detected if omitted)")
	cmd.Flags().StringVar(&instance, "instance", "", "Instance slug for idempotent state isolation (required)")
	cmd.Flags().StringVar(&paramsFile, "params", "", "Optional JSON file with parameter overrides")
	cmd.Flags().StringVar(&stateFile, "state-file", "", "Optional existing state file to compute skip/resume actions")
	cmd.Flags().IntVar(&tableQuota, "table-quota", 0, "Optional tenant table quota limit override (defaults to blueprint trialTableLimit)")
	cmd.Flags().StringVar(&outFile, "out", "", "Write generated install plan JSON to file")
	_ = cmd.MarkFlagRequired("dir")
	_ = cmd.MarkFlagRequired("instance")
	return cmd
}

func newCmdTemplateInstall(f *cmdutil.Factory) *cobra.Command {
	var planFile, stateFile string
	var rollbackOnFail, confirm bool
	var tableQuota int
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Execute idempotent DAG installation (draft_only, never publishes pages)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmdutil.RequireFlag(planFile != "", "plan"); err != nil {
				return err
			}
			if !confirm {
				return lterrors.NewConfirmationError("template install mutates tenant resources; re-run with --confirm after reviewing the plan")
			}
			if err := cmdutil.RequireHostConfigured(f.Config.Host); err != nil {
				return err
			}
			raw, err := os.ReadFile(planFile)
			if err != nil {
				return fmt.Errorf("read plan file %s: %w", planFile, err)
			}
			var plan tpl.InstallPlan
			if err := json.Unmarshal(raw, &plan); err != nil {
				return lterrors.NewValidationError(lterrors.SubtypeInvalidArgument, "invalid plan JSON: %s", err.Error()).WithCause(err)
			}
			c := client.NewClient(f.Config.Host, f.Config.Token)
			api := tpl.NewClientAPI(c)
			res, err := tpl.ExecuteInstall(api, tpl.InstallOptions{
				Plan:           &plan,
				StateFile:      stateFile,
				RollbackOnFail: rollbackOnFail,
				TableQuota:     tableQuota,
			})
			if res != nil {
				format := output.Format(cmd.Flag("format").Value.String())
				if wErr := f.NewWriter(format, "template.install").Write(res); wErr != nil && err == nil {
					return wErr
				}
			}
			return err
		},
	}
	cmd.Flags().StringVar(&planFile, "plan", "", "Path to install plan JSON generated by template plan (required)")
	cmd.Flags().StringVar(&stateFile, "state-file", "", "Optional state ledger file path (defaults to ~/.config/lingtong/installations/...)")
	cmd.Flags().BoolVar(&rollbackOnFail, "rollback-on-fail", false, "Reverse-delete newly created pages/views/empty folders on failure (never deletes tables)")
	cmd.Flags().IntVar(&tableQuota, "table-quota", 0, "Optional tenant table quota limit override")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "Confirm execution of the installation plan")
	_ = cmd.MarkFlagRequired("plan")
	return cmd
}

func newCmdTemplateStatus(f *cmdutil.Factory) *cobra.Command {
	var stateFile string
	var verifyRemote bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show local installation state and optionally detect remote drift",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmdutil.RequireFlag(stateFile != "", "state-file"); err != nil {
				return err
			}
			var api tpl.LingtongAPI
			if verifyRemote {
				if err := cmdutil.RequireHostConfigured(f.Config.Host); err != nil {
					return err
				}
				api = tpl.NewClientAPI(client.NewClient(f.Config.Host, f.Config.Token))
			}
			report, err := tpl.CheckStatus(api, stateFile, verifyRemote)
			if err != nil {
				return err
			}
			format := output.Format(cmd.Flag("format").Value.String())
			return f.NewWriter(format, "template.status").Write(report)
		},
	}
	cmd.Flags().StringVar(&stateFile, "state-file", "", "Path to installation state file (required)")
	cmd.Flags().BoolVar(&verifyRemote, "verify-remote", false, "Read live remote resources to detect schema/view/page drift")
	_ = cmd.MarkFlagRequired("state-file")
	return cmd
}

func newCmdTemplateUninstall(f *cmdutil.Factory) *cobra.Command {
	var stateFile, pkPrefix string
	var cleanupPagesOnly, purgeDemo, purgeTables, confirm bool
	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Safely remove managed pages/views/empty folders (protects tables by default)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmdutil.RequireFlag(stateFile != "", "state-file"); err != nil {
				return err
			}
			if !confirm {
				return lterrors.NewConfirmationError("template uninstall deletes remote resources; re-run with --confirm")
			}
			if err := cmdutil.RequireHostConfigured(f.Config.Host); err != nil {
				return err
			}
			api := tpl.NewClientAPI(client.NewClient(f.Config.Host, f.Config.Token))
			res, err := tpl.ExecuteUninstall(api, tpl.UninstallOptions{
				StateFile:        stateFile,
				CleanupPagesOnly: cleanupPagesOnly,
				PurgeDemo:        purgeDemo,
				PurgeTables:      purgeTables,
				PKPrefix:         pkPrefix,
			})
			if res != nil {
				format := output.Format(cmd.Flag("format").Value.String())
				if wErr := f.NewWriter(format, "template.uninstall").Write(res); wErr != nil && err == nil {
					return wErr
				}
			}
			return err
		},
	}
	cmd.Flags().StringVar(&stateFile, "state-file", "", "Path to installation state file (required)")
	cmd.Flags().BoolVar(&cleanupPagesOnly, "cleanup-pages-only", false, "Delete managed pages only; keep views, folders, and tables")
	cmd.Flags().BoolVar(&purgeDemo, "purge-demo", false, "Delete only rows whose primary key starts with sample:: (or --pk-prefix)")
	cmd.Flags().BoolVar(&purgeTables, "purge-tables", false, "Also delete managed data tables (DANGEROUS; off by default)")
	cmd.Flags().StringVar(&pkPrefix, "pk-prefix", tpl.DefaultPKPrefix, "Synthetic primary key prefix to purge")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "Confirm uninstall execution")
	_ = cmd.MarkFlagRequired("state-file")
	return cmd
}

func newCmdTemplatePurgeDemo(f *cmdutil.Factory) *cobra.Command {
	var stateFile, pkPrefix string
	var confirm bool
	cmd := &cobra.Command{
		Use:   "purge-demo",
		Short: "Delete only synthetic demo rows matching the sample:: primary key prefix",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmdutil.RequireFlag(stateFile != "", "state-file"); err != nil {
				return err
			}
			if !confirm {
				return lterrors.NewConfirmationError("template purge-demo deletes matching demo records; re-run with --confirm")
			}
			if err := cmdutil.RequireHostConfigured(f.Config.Host); err != nil {
				return err
			}
			api := tpl.NewClientAPI(client.NewClient(f.Config.Host, f.Config.Token))
			res, err := tpl.PurgeDemo(api, stateFile, pkPrefix)
			if err != nil {
				return err
			}
			format := output.Format(cmd.Flag("format").Value.String())
			return f.NewWriter(format, "template.purge-demo").Write(res)
		},
	}
	cmd.Flags().StringVar(&stateFile, "state-file", "", "Path to installation state file (required)")
	cmd.Flags().StringVar(&pkPrefix, "pk-prefix", tpl.DefaultPKPrefix, "Synthetic primary key prefix (must end with ::)")
	cmd.Flags().BoolVar(&confirm, "confirm", false, "Confirm deleting sample rows")
	_ = cmd.MarkFlagRequired("state-file")
	return cmd
}

func writeJSONFile(path string, v interface{}, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("create dir for %s: %w", path, err)
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, mode)
}
