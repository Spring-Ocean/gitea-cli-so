package cli

import (
	"context"

	"github.com/Spring-Ocean/gitea-cli-so/internal/app"
	"github.com/Spring-Ocean/gitea-cli-so/internal/app/wiki"
	"github.com/Spring-Ocean/gitea-cli-so/internal/tui"
	"github.com/spf13/cobra"
)

type wikiOptions struct {
	title       string
	content     string
	contentFile string
	message     string
}

// addWikiCommands 注册 Wiki 页面浏览、修订历史与受确认的创建／编辑／删除入口。
// 所有子命令共用 wiki.Service 与确认流程，缺参时在交互终端提供列表单选或输入引导。
func addWikiCommands(root *cobra.Command, r *runtime) {
	group := &cobra.Command{
		Use:   "wiki",
		Short: "Read, create, edit, and delete repository wiki pages",
	}

	filter := wiki.Filter{
		Page:  1,
		Limit: 30,
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "List repository wiki pages with bounded pagination",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, args []string) error {
			base, err := r.commonService(command, false)
			if err != nil {
				return err
			}
			result, err := (wiki.Service{Service: base}).List(command.Context(), filter)
			if err != nil {
				return err
			}
			return r.printResult(command, result)
		},
	}
	list.Flags().StringVar(&filter.Search, "search", "", "Match a wiki title or sub_url across the bounded collection")
	list.Flags().IntVar(&filter.Page, "page", 1, "Read this page")
	list.Flags().IntVar(&filter.Limit, "limit", 30, "Read up to 100 wiki pages per page")
	list.Flags().BoolVar(&filter.All, "all", false, "Read subsequent pages within the 10000-item limit")
	group.AddCommand(list)

	view := &cobra.Command{
		Use:   "view [PAGE]",
		Short: "Read a wiki page as decoded UTF-8 Markdown",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			base, err := r.commonService(command, false)
			if err != nil {
				return err
			}
			service := wiki.Service{Service: base}
			pageName, err := r.wikiPage(command, service, args)
			if err != nil {
				return err
			}
			result, err := service.View(command.Context(), pageName)
			if err != nil {
				return err
			}
			return r.printResult(command, result)
		},
	}
	group.AddCommand(view)

	revPage, revLimit, revAll := 1, 30, false
	revisions := &cobra.Command{
		Use:   "revisions [PAGE]",
		Short: "List commit revisions for a wiki page",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			base, err := r.commonService(command, false)
			if err != nil {
				return err
			}
			service := wiki.Service{Service: base}
			pageName, err := r.wikiPage(command, service, args)
			if err != nil {
				return err
			}
			result, err := service.Revisions(command.Context(), pageName, revPage, revLimit, revAll)
			if err != nil {
				return err
			}
			return r.printResult(command, result)
		},
	}
	revisions.Flags().IntVar(&revPage, "page", 1, "Read this page")
	revisions.Flags().IntVar(&revLimit, "limit", 30, "Read up to 100 revisions per page")
	revisions.Flags().BoolVar(&revAll, "all", false, "Read subsequent pages within the 10000-item limit")
	group.AddCommand(revisions)

	for _, operation := range []string{"create", "edit", "delete"} {
		options := &wikiOptions{}
		use := operation + " [PAGE]"
		args := cobra.MaximumNArgs(1)
		if operation == "create" {
			use = "create"
			args = cobra.NoArgs
		}
		opName := "wiki." + operation
		command := &cobra.Command{
			Use:   use,
			Short: "Prepare, preview, and apply wiki " + operation,
			Args:  args,
			RunE: func(command *cobra.Command, args []string) error {
				return r.runWikiWrite(command, opName, args, options)
			},
		}
		if operation != "delete" {
			command.Flags().StringVar(&options.title, "title", "", "Set the wiki page title")
			command.Flags().StringVar(&options.content, "content", "", "Set wiki page content as UTF-8 Markdown")
			command.Flags().StringVar(&options.contentFile, "content-file", "", "Read wiki content from a UTF-8 file up to 256 KiB")
			command.Flags().StringVar(&options.message, "message", "", "Set the wiki commit message")
		}
		group.AddCommand(command)
	}

	root.AddCommand(group)
}

// runWikiWrite 补齐 Wiki 写入参数与页面目标，预览变更并在确认后提交计划。
// --content 与 --content-file 互斥；非交互模式下缺参或缺少 --yes 时零写入报错。
func (r *runtime) runWikiWrite(command *cobra.Command, operation string, args []string, options *wikiOptions) error {
	if command.Flags().Changed("content") && command.Flags().Changed("content-file") {
		return app.Wrap(app.InvalidArgument, "Use one wiki content source: --content or --content-file.", nil)
	}
	if !r.interactive(command) {
		if !r.options.yes {
			return app.Wrap(app.InvalidArgument, "Wiki writes require complete input and --yes in non-interactive mode.", nil)
		}
		if operation == "wiki.create" {
			if !command.Flags().Changed("title") || (!command.Flags().Changed("content") && !command.Flags().Changed("content-file")) {
				return app.Wrap(app.InvalidArgument, "Provide --title and --content or --content-file in non-interactive mode.", nil)
			}
		} else if len(args) == 0 {
			return app.Wrap(app.InvalidArgument, "Provide a wiki page name in non-interactive mode.", nil)
		} else if operation == "wiki.edit" && !command.Flags().Changed("title") && !command.Flags().Changed("content") && !command.Flags().Changed("content-file") && !command.Flags().Changed("message") {
			return app.Wrap(app.InvalidArgument, "Provide at least one change (--title, --content, --content-file, or --message) in non-interactive mode.", nil)
		}
	}
	base, err := r.commonService(command, true)
	if err != nil {
		return err
	}
	service := wiki.Service{Service: base}
	request := wiki.Request{Operation: operation}

	if operation == "wiki.create" {
		if command.Flags().Changed("title") {
			request.Title = &options.title
		} else {
			value, askErr := r.ask(command, "Wiki page title")
			if askErr != nil {
				return askErr
			}
			request.Title = &value
		}
	} else {
		pageName, pageErr := r.wikiPage(command, service, args)
		if pageErr != nil {
			return pageErr
		}
		request.Page = pageName
	}

	if operation != "wiki.delete" {
		if command.Flags().Changed("title") && operation != "wiki.create" {
			request.Title = &options.title
		}
		if command.Flags().Changed("content") {
			request.Content = &options.content
		}
		if command.Flags().Changed("content-file") {
			value, readErr := readBodyFile(options.contentFile)
			if readErr != nil {
				return readErr
			}
			request.Content = &value
		}
		if command.Flags().Changed("message") {
			request.Message = &options.message
		}
		if operation == "wiki.create" && request.Content == nil {
			value, askErr := r.ask(command, "Wiki page content")
			if askErr != nil {
				return askErr
			}
			request.Content = &value
		}
		if operation == "wiki.edit" && request.Title == nil && request.Content == nil && request.Message == nil {
			if err := r.editFlags(command); err != nil {
				return err
			}
			changed := false
			for _, name := range []string{"title", "content", "content-file", "message"} {
				changed = changed || command.Flags().Changed(name)
			}
			if !changed {
				return noChanges(command)
			}
			return r.runWikiWrite(command, operation, []string{request.Page}, options)
		}
	}

	if !r.options.yes && !r.interactive(command) {
		return app.Wrap(app.InvalidArgument, "Wiki writes require complete input and --yes in non-interactive mode.", nil)
	}
	plan, err := service.Prepare(command.Context(), request)
	if err != nil {
		return err
	}
	preview, err := plan.Preview()
	if err != nil {
		return err
	}
	if err := r.businessPreview(command, preview.Context, preview); err != nil {
		return err
	}
	if err := r.confirm(command, "Apply this exact wiki operation", r.options.yes); err != nil {
		return err
	}
	result, err := service.Commit(command.Context(), plan)
	if err != nil {
		return err
	}
	return r.printResult(command, result)
}

// wikiPage 保留显式传入的页面名；仅在交互终端缺参时列出远端 Wiki 页面供单选。
// 优先使用 sub_url 作为精确路径键，标题为空时回退。
func (r *runtime) wikiPage(command *cobra.Command, service wiki.Service, args []string) (string, error) {
	if len(args) > 0 {
		return args[0], nil
	}
	if !r.interactive(command) {
		return "", app.Wrap(app.InvalidArgument, "Provide a wiki page name; selection requires an interactive terminal.", nil)
	}
	selected, err := r.selectChoices(command, "Select wiki page · "+service.Target.Repository, false, func(ctx context.Context, page int, search string) (tui.Page, error) {
		result, err := service.List(ctx, wiki.Filter{
			Search: search,
			Page:   page,
			Limit:  30,
		})
		if err != nil {
			return tui.Page{}, err
		}
		found, ok := result.Items[0].Data.(app.Page[wiki.Meta])
		if !ok {
			return tui.Page{}, app.Wrap(app.ServerError, "The wiki selector received an invalid page.", nil)
		}
		choices := make([]tui.Choice, 0, len(found.Items))
		for _, meta := range found.Items {
			id := meta.SubURL
			if id == "" {
				id = meta.Title
			}
			choices = append(choices, tui.Choice{
				ID:          id,
				Label:       r.options.redactor.Text(meta.Title),
				Description: r.options.redactor.Text(meta.LastCommit.SHA),
			})
		}
		return tui.Page{
			Choices: choices,
			HasMore: found.HasMore,
		}, nil
	})
	if err != nil {
		return "", err
	}
	return selected[0].ID, nil
}
