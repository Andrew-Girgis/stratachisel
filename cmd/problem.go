package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Andrew-Girgis/stratachisel/internal/config"
	"github.com/Andrew-Girgis/stratachisel/internal/render"
	"github.com/Andrew-Girgis/stratachisel/internal/strata"
	"github.com/Andrew-Girgis/stratachisel/internal/workspace"
	"github.com/spf13/cobra"
)

// typeFlagNames are the names the --type flag is documented with.
var typeFlagNames = map[string]string{
	strata.QuestionTypeEducational: "analytical",
	strata.QuestionTypeTechnical:   "concept",
}

func typeFlagName(qtype string) string {
	if name, ok := typeFlagNames[qtype]; ok {
		return name
	}
	return qtype
}

const (
	typeUsage     = "Question type: analytical, algorithm, ml_coding, stats_coding, concept, or visual"
	langUsage     = "Language: sql, python, mysql, r, mssql, pyspark, oracle, or polars"
	modeUsage     = "ML and Stats Coding: solve or debug"
	inferredUsage = " (default: from the local folder, else analytical)"
)

// variantFlags are the flags that pick a question and the version of it to use.
type variantFlags struct {
	qtype, lang, mode, framework string
}

func (f *variantFlags) registerType(cmd *cobra.Command) {
	cmd.Flags().StringVarP(&f.qtype, "type", "t", "", typeUsage+inferredUsage)
}

func (f *variantFlags) registerCode(cmd *cobra.Command) {
	cmd.Flags().StringVarP(&f.lang, "lang", "l", "", langUsage+" (default: from the local folder, else your config)")
	cmd.Flags().StringVar(&f.mode, "mode", "", modeUsage)
	cmd.Flags().StringVar(&f.framework, "framework", "", "ML and Stats Coding: framework, e.g. numpy")
}

// problem is a question, the version of it to use, and its local folder, if any.
type problem struct {
	id        int
	qtype     string
	codeType  strata.CodeType
	mode      string // ML and Stats Coding only
	framework string // ML and Stats Coding only

	dir  string                 // "" if there is no local folder
	meta *workspace.ProblemMeta // nil if there is no local folder
}

func hasModes(qtype string) bool {
	return qtype == strata.QuestionTypeMLCoding || qtype == strata.QuestionTypeStatsCoding
}

func checkMode(mode, qtype string) error {
	if mode == "" {
		return nil
	}
	if mode != strata.ModeSolve && mode != strata.ModeDebug {
		return fmt.Errorf("unknown mode %q (want solve or debug)", mode)
	}
	if !hasModes(qtype) {
		return fmt.Errorf("--mode is only for ml_coding and stats_coding questions, not %s", typeFlagName(qtype))
	}
	return nil
}

func parseID(s string) (int, error) {
	id, err := strconv.Atoi(s)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid question ID %q", s)
	}
	return id, nil
}

// findProblem resolves the question given by args, or the one whose folder we
// are in if args is empty. What the flags leave open is taken from the local
// folder, then from the configuration.
func findProblem(args []string, flags variantFlags, cfg config.Config, root string) (*problem, error) {
	if len(args) == 0 {
		dir, meta, err := discover(".")
		if err != nil {
			return nil, err
		}
		return newProblem(meta.QuestionID, dir, meta, flags, cfg)
	}
	id, err := parseID(args[0])
	if err != nil {
		return nil, err
	}
	dir, meta, err := findLocal(root, id)
	if err != nil {
		return nil, err
	}
	return newProblem(id, dir, meta, flags, cfg)
}

func discover(start string) (string, *workspace.ProblemMeta, error) {
	dir, meta, err := workspace.Discover(start)
	if errors.Is(err, workspace.ErrNotInProblem) {
		return "", nil, fmt.Errorf("%w; go to one or give a question ID", err)
	}
	return dir, meta, err
}

// findLocal is workspace.FindByID, except that a question without a folder is
// not an error.
func findLocal(root string, id int) (string, *workspace.ProblemMeta, error) {
	dir, meta, err := workspace.FindByID(root, id)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil, nil
	}
	return dir, meta, err
}

func newProblem(id int, dir string, meta *workspace.ProblemMeta, flags variantFlags, cfg config.Config) (*problem, error) {
	pr := &problem{id: id, dir: dir, meta: meta, qtype: strata.QuestionTypeEducational}
	if flags.qtype != "" {
		qtype, err := strata.NormalizeQuestionType(flags.qtype)
		if err != nil {
			return nil, err
		}
		pr.qtype = qtype
		if meta != nil && meta.QuestionType != qtype {
			pr.dir, pr.meta = "", nil // the folder is for another question
		}
	} else if meta != nil {
		pr.qtype = meta.QuestionType
	}

	if err := checkMode(flags.mode, pr.qtype); err != nil {
		return nil, err
	}
	if hasModes(pr.qtype) {
		pr.mode, pr.framework = flags.mode, flags.framework
		if pr.meta != nil {
			pr.mode = firstNonEmpty(pr.mode, pr.meta.Mode)
			pr.framework = firstNonEmpty(pr.framework, pr.meta.Framework)
		}
	}

	var err error
	switch {
	case strata.IsFunctionType(pr.qtype):
		pr.codeType = strata.CodeTypePython
	case flags.lang != "":
		pr.codeType, err = strata.ParseCodeType(flags.lang)
	case pr.meta != nil && pr.meta.CodeType.Valid():
		pr.codeType = pr.meta.CodeType
	case pr.qtype == strata.QuestionTypeVisual:
		pr.codeType = strata.CodeTypePython
	default:
		pr.codeType, err = defaultCodeType(cfg)
	}
	return pr, err
}

func defaultCodeType(cfg config.Config) (strata.CodeType, error) {
	ct, err := strata.ParseCodeType(cfg.DefaultLanguage)
	if err != nil {
		return 0, fmt.Errorf("default_language: %w", err)
	}
	return ct, nil
}

func (pr *problem) variant() render.Variant {
	return render.Variant{QuestionType: pr.qtype, CodeType: pr.codeType, Framework: pr.framework, Mode: pr.mode}
}

// fetch gets the question from StrataScratch.
func (pr *problem) fetch(ctx context.Context, client *strata.Client, withSolution bool) (*strata.Question, error) {
	params := strata.GetQuestionParams{
		QuestionID:      pr.id,
		QuestionType:    pr.qtype,
		IncludeSolution: withSolution,
		Mode:            pr.mode,
		Framework:       pr.framework,
	}
	if !strata.IsFunctionType(pr.qtype) && pr.qtype != strata.QuestionTypeTechnical {
		params.CodeType = pr.codeType
	}
	q, err := client.GetQuestion(ctx, params)
	if toolErr, ok := errors.AsType[*strata.ToolError](err); ok && toolErr.Code == "not_found" {
		return nil, fmt.Errorf("there is no %s question %d; if it is of another type, give its --type", render.TypeLabels[pr.qtype], pr.id)
	}
	return q, err
}

func (a *app) fetchQuestion(ctx context.Context, pr *problem, withSolution bool) (q *strata.Question, err error) {
	err = a.withClient(func(client *strata.Client) error {
		q, err = pr.fetch(ctx, client, withSolution)
		return err
	})
	return q, err
}

// commandFor returns a command line that applies name to pr, for hints to the
// user. The ID and type are left out where the command would work without them.
func (pr *problem) commandFor(name string, inFolder bool) string {
	parts := []string{"stratachisel", name}
	if !inFolder {
		parts = append(parts, strconv.Itoa(pr.id))
		if pr.meta == nil && pr.qtype != strata.QuestionTypeEducational {
			parts = append(parts, "--type", pr.qtype)
		}
	}
	return strings.Join(parts, " ")
}

// tests returns the sample tests saved in the local folder, if there is one.
func (pr *problem) tests() []strata.FunctionTest {
	if pr.meta == nil {
		return nil
	}
	return pr.meta.Tests
}

// source is code to run or submit for a question.
type source struct {
	*problem
	path string
	code string
}

// findSource resolves the [id|file] argument of run and submit, with id being
// the value of --id, or 0.
func findSource(args []string, id int, flags variantFlags) (*source, error) {
	cfg, root, err := workspaceConfig()
	if err != nil {
		return nil, err
	}
	if id < 0 {
		return nil, fmt.Errorf("invalid question ID %d", id)
	}

	path := ""
	if len(args) == 1 {
		if argID, err := strconv.Atoi(args[0]); err == nil {
			if argID <= 0 {
				return nil, fmt.Errorf("invalid question ID %q", args[0])
			}
			if id != 0 && id != argID {
				return nil, fmt.Errorf("question ID %d does not match --id %d", argID, id)
			}
			id = argID
		} else {
			path = args[0]
			if info, err := os.Stat(path); err != nil {
				return nil, fmt.Errorf("%q is neither a question ID nor a file: %w", path, err)
			} else if !info.Mode().IsRegular() {
				return nil, fmt.Errorf("%s is not a regular file", path)
			}
		}
	}

	var pr *problem
	if path != "" {
		pr, err = problemOfFile(path, id, flags, cfg, root)
	} else {
		pr, err = problemWithSolution(id, flags, cfg, root)
	}
	if err != nil {
		return nil, err
	}
	switch pr.qtype {
	case strata.QuestionTypeTechnical, strata.QuestionTypeVisual:
		return nil, fmt.Errorf("StrataScratch's API cannot run or check %s questions; use the website for question %d", typeFlagName(pr.qtype), pr.id)
	}

	src := &source{problem: pr, path: path}
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		src.code = string(data)
	} else if err := src.readSolution(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(src.code) == "" {
		return nil, fmt.Errorf("%s is empty", src.path)
	}
	return src, nil
}

// problemWithSolution finds the question whose solution file is to be used.
func problemWithSolution(id int, flags variantFlags, cfg config.Config, root string) (*problem, error) {
	var args []string
	if id != 0 {
		args = []string{strconv.Itoa(id)}
	}
	pr, err := findProblem(args, flags, cfg, root)
	if err != nil {
		return nil, err
	}
	if pr.meta == nil {
		return nil, fmt.Errorf("there is no local folder for %s question %d; create it with `%s`", typeFlagName(pr.qtype), pr.id, pr.commandFor("open", false))
	}
	return pr, nil
}

// problemOfFile finds the question that a file is for: id if it is not 0, else
// the one whose folder the file is in.
func problemOfFile(path string, id int, flags variantFlags, cfg config.Config, root string) (*problem, error) {
	dir, meta, err := workspace.Discover(filepath.Dir(path))
	switch {
	case errors.Is(err, workspace.ErrNotInProblem) && id == 0:
		return nil, fmt.Errorf("%s is not in a problem folder; say which question it is for with --id", path)
	case err != nil && !errors.Is(err, workspace.ErrNotInProblem):
		return nil, err
	case err != nil || id != 0 && id != meta.QuestionID:
		if dir, meta, err = findLocal(root, id); err != nil {
			return nil, err
		}
	default:
		id = meta.QuestionID
	}

	pr, err := newProblem(id, dir, meta, flags, cfg)
	if err != nil {
		return nil, err
	}
	if flags.lang == "" && !strata.IsFunctionType(pr.qtype) {
		pr.codeType = codeTypeOfFile(path, pr.codeType, cfg)
	}
	return pr, nil
}

// codeTypeOfFile returns want if it fits the extension of the file, else the
// language that the extension stands for.
func codeTypeOfFile(path string, want strata.CodeType, cfg config.Config) strata.CodeType {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == want.Extension() {
		return want
	}
	if ct, err := defaultCodeType(cfg); err == nil && ext == ct.Extension() {
		return ct
	}
	for _, ct := range []strata.CodeType{strata.CodeTypeSQL, strata.CodeTypePython, strata.CodeTypeR} {
		if ext == ct.Extension() {
			return ct
		}
	}
	return want
}

// readSolution reads the solution in the problem's folder. A folder can hold one
// for each file extension, so --lang can pick another than the current one.
func (src *source) readSolution() error {
	meta := *src.meta
	if ext := src.codeType.Extension(); ext != filepath.Ext(meta.SolutionFile) {
		meta.SolutionFile = strings.TrimSuffix(meta.SolutionFile, filepath.Ext(meta.SolutionFile)) + ext
	}
	src.path = filepath.Join(src.dir, meta.SolutionFile)
	code, err := workspace.ReadSolution(src.dir, &meta)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s does not exist; create it with `stratachisel open %d --lang %s`", src.path, src.id, src.codeType)
	}
	src.code = code
	return err
}

// confirm asks the user a yes/no question unless yes is set. If there is nobody
// to ask, it returns an error that starts with refusal.
func (a *app) confirm(cmd *cobra.Command, yes bool, question, refusal string) error {
	if yes {
		return nil
	}
	if _, tty := a.terminal(cmd.InOrStdin()); !tty {
		return fmt.Errorf("%s; pass --yes to go ahead", refusal)
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "%s [y/N] ", question)
	answer, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if err != nil {
		fmt.Fprintln(cmd.ErrOrStderr()) // the user pressed Ctrl-D, not Enter
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return nil
	}
	return errors.New("cancelled")
}

// printJSON writes v, or v as it is if it is already JSON, indented.
func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
