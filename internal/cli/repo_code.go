package cli

import (
	"fmt"
	"strings"

	"github.com/Spring-Ocean/gitea-cli-so/internal/app"
	"github.com/Spring-Ocean/gitea-cli-so/internal/app/repository"
	"github.com/spf13/cobra"
)

// addRepoCodeCommands 注册远端文件内容、原始文件、Git 目录树与分支对比子命令。
// 所有命令均无本地 Git 依赖，支持非仓库目录通过 --instance 与 --repo 直接调用。
func addRepoCodeCommands(group *cobra.Command, r *runtime) {
	contentRef := ""
	contentCmd := &cobra.Command{
		Use:   "content [PATH]",
		Short: "Read a repository file or directory listing",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			path := ""
			if len(args) > 0 {
				path = args[0]
			}
			base, err := r.commonService(command, false)
			if err != nil {
				return err
			}
			result, err := repository.Content(command.Context(), base.Auth, base.Target, base.Version, path, contentRef)
			if err != nil {
				return err
			}
			return r.printResult(command, result)
		},
	}
	contentCmd.Flags().StringVar(&contentRef, "ref", "", "Branch, tag, or commit reference")
	group.AddCommand(contentCmd)

	rawRef := ""
	rawOutput := ""
	rawCmd := &cobra.Command{
		Use:   "raw [PATH]",
		Short: "Read raw file content or download it without overwriting",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			path := ""
			if len(args) > 0 {
				path = args[0]
			} else if !r.interactive(command) {
				return app.Wrap(app.InvalidArgument, "Provide a repository file path in non-interactive mode.", nil)
			} else {
				value, askErr := r.ask(command, "Repository file path")
				if askErr != nil {
					return askErr
				}
				path = value
			}
			base, err := r.commonService(command, false)
			if err != nil {
				return err
			}
			result, err := repository.Raw(command.Context(), base.Auth, base.Target, base.Version, path, rawRef, rawOutput, 0)
			if err != nil {
				return err
			}
			if !r.options.json && rawOutput == "" {
				rawData, ok := result.Items[0].Data.(repository.RawResult)
				if ok {
					if rawData.IsBinary {
						return app.Wrap(app.InvalidArgument, "Binary file content cannot be printed to the terminal. Use --output <file> to download.", nil)
					}
					if _, writeErr := fmt.Fprint(command.OutOrStdout(), rawData.Content); writeErr != nil {
						return app.Wrap(app.IOError, "Unable to write raw file content.", writeErr)
					}
					if rawData.Truncated {
						fmt.Fprintln(command.ErrOrStderr(), "\nOutput truncated at 256 KiB. Use --output <file> for complete content.")
					}
					return nil
				}
			}
			return r.printResult(command, result)
		},
	}
	rawCmd.Flags().StringVar(&rawRef, "ref", "", "Branch, tag, or commit reference")
	rawCmd.Flags().StringVar(&rawOutput, "output", "", "Save raw file content to a new local path without overwriting")
	group.AddCommand(rawCmd)

	treeRecursive := false
	treePage, treeLimit := 1, 30
	treeCmd := &cobra.Command{
		Use:   "tree [REF]",
		Short: "Read the Git tree of a branch, tag, or commit",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			ref := ""
			if len(args) > 0 {
				ref = args[0]
			}
			base, err := r.commonService(command, false)
			if err != nil {
				return err
			}
			result, err := repository.Tree(command.Context(), base.Auth, base.Target, base.Version, ref, treeRecursive, treePage, treeLimit)
			if err != nil {
				return err
			}
			return r.printResult(command, result)
		},
	}
	treeCmd.Flags().BoolVar(&treeRecursive, "recursive", false, "List tree entries recursively")
	treeCmd.Flags().IntVar(&treePage, "page", 1, "Read this page")
	treeCmd.Flags().IntVar(&treeLimit, "limit", 30, "Read up to 100 entries per page")
	group.AddCommand(treeCmd)

	cmpBase, cmpHead := "", ""
	cmpPage, cmpLimit := 1, 30
	compareCmd := &cobra.Command{
		Use:   "compare [BASE...HEAD]",
		Short: "Compare two branches, tags, or commits",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			baseRef, headRef := cmpBase, cmpHead
			if len(args) == 1 {
				if command.Flags().Changed("base") || command.Flags().Changed("head") {
					return app.Wrap(app.InvalidArgument, "Specify either BASE...HEAD or --base and --head, not both.", nil)
				}
				left, right, ok := strings.Cut(args[0], "...")
				if !ok || left == "" || right == "" {
					return app.Wrap(app.InvalidArgument, "Specify comparison range in BASE...HEAD format.", nil)
				}
				baseRef, headRef = left, right
			} else if baseRef == "" || headRef == "" {
				if !r.interactive(command) {
					return app.Wrap(app.InvalidArgument, "Provide BASE...HEAD or both --base and --head.", nil)
				}
				var askErr error
				if baseRef == "" {
					baseRef, askErr = r.ask(command, "Base ref")
					if askErr != nil {
						return askErr
					}
				}
				if headRef == "" {
					headRef, askErr = r.ask(command, "Head ref")
					if askErr != nil {
						return askErr
					}
				}
			}
			base, err := r.commonService(command, false)
			if err != nil {
				return err
			}
			result, err := repository.Compare(command.Context(), base.Auth, base.Target, base.Version, baseRef, headRef, cmpPage, cmpLimit)
			if err != nil {
				return err
			}
			return r.printResult(command, result)
		},
	}
	compareCmd.Flags().StringVar(&cmpBase, "base", "", "Base branch, tag, or commit")
	compareCmd.Flags().StringVar(&cmpHead, "head", "", "Head branch, tag, or commit")
	compareCmd.Flags().IntVar(&cmpPage, "page", 1, "Read this page")
	compareCmd.Flags().IntVar(&cmpLimit, "limit", 30, "Read up to 100 commits per page")
	group.AddCommand(compareCmd)
}
