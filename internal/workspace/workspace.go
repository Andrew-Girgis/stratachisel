// Package workspace manages the local folders in which questions are solved.
package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Andrew-Girgis/stratachisel/internal/strata"
)

const (
	ProblemFile = "problem.md"

	agentsFile   = "AGENTS.md"
	claudeFile   = "CLAUDE.md"
	solutionStem = "solution"

	maxDirName = 100
)

var metaFile = filepath.Join(".stratachisel", "problem.json")

// ErrNotInProblem is returned by Discover outside of a problem folder.
var ErrNotInProblem = errors.New("not inside a StrataScratch problem folder")

// ProblemMeta is the machine-readable description of a problem folder, stored in
// .stratachisel/problem.json.
type ProblemMeta struct {
	QuestionID   int               `json:"question_id"`
	Slug         string            `json:"slug"`
	Title        string            `json:"title"`
	QuestionType string            `json:"question_type"`
	Difficulty   strata.Difficulty `json:"difficulty"`
	CodeType     strata.CodeType   `json:"code_type"`
	Language     string            `json:"language"`
	Framework    string            `json:"framework,omitempty"` // ML and Stats Coding only
	Mode         string            `json:"mode,omitempty"`      // ML and Stats Coding only
	// SolutionFile is a file name relative to the problem folder.
	SolutionFile string `json:"solution_file"`
	// Hints are spoilers; the last one often contains the whole solution.
	Hints     []string              `json:"hints,omitempty"`
	Tests     []strata.FunctionTest `json:"tests,omitempty"`
	Datasets  []strata.Dataset      `json:"datasets,omitempty"`
	UpdatedAt time.Time             `json:"updated_at"`
}

// FileStatus says what happened to a file that may hold the user's edits.
type FileStatus string

const (
	Created     FileStatus = "created"
	Preserved   FileStatus = "preserved" // it already existed and was left alone
	Overwritten FileStatus = "overwritten"
)

// InitResult is the result of InitRoot.
type InitResult struct {
	Root   string // absolute
	Agents FileStatus
	Claude FileStatus
}

// ScaffoldOptions controls how a question is set up. An empty field keeps the
// folder's existing choice, if it has one.
type ScaffoldOptions struct {
	// CodeType is the language for questions that are not function-style, which
	// are always Python. Defaults to SQL.
	CodeType strata.CodeType
	// QuestionType is used when the question does not carry its type, as the API
	// omits it for all but function-style questions. Defaults to educational.
	QuestionType string
	// Framework is for ML and Stats Coding only. Defaults like StarterCode.
	Framework string
	// Force overwrites the solution and the folder's AGENTS.md and CLAUDE.md. It
	// does not affect the workspace root's files; use InitRoot for those.
	Force bool
}

// ScaffoldResult is the result of Scaffold. Paths are absolute.
type ScaffoldResult struct {
	Root         InitResult
	ProblemDir   string
	ProblemPath  string
	SolutionPath string
	Solution     FileStatus
	// VariantChanged reports that the solution was preserved but was started for
	// another language, framework or mode, e.g. pandas code in a folder that is
	// now set to Polars.
	VariantChanged bool
	Meta           *ProblemMeta
}

// InitRoot creates the workspace root and its tutor instructions for coding
// agents. Existing instructions are only overwritten if force is set.
func InitRoot(root string, force bool) (InitResult, error) {
	root, err := absRoot(root)
	if err != nil {
		return InitResult{}, err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return InitResult{}, fmt.Errorf("create workspace: %w", err)
	}
	res := InitResult{Root: root}
	res.Agents, res.Claude, err = writeAgentFiles(root, renderRootAgents(), force)
	return res, err
}

// Scaffold creates or refreshes the folder for q under root. problem.md and
// problem.json are always rewritten; files the user may have edited are only
// overwritten if opts.Force is set.
func Scaffold(root string, q *strata.Question, opts ScaffoldOptions) (*ScaffoldResult, error) {
	root, err := absRoot(root)
	if err != nil {
		return nil, err
	}
	if q == nil {
		return nil, errors.New("scaffold: question must not be nil")
	}
	q = normalized(q)
	dir := filepath.Join(root, dirName(q))
	meta, prev, err := planProblem(dir, q, opts)
	if err != nil {
		return nil, err
	}

	res := &ScaffoldResult{
		ProblemDir:   dir,
		ProblemPath:  filepath.Join(dir, ProblemFile),
		SolutionPath: filepath.Join(dir, meta.SolutionFile),
		Meta:         meta,
	}
	if res.Root, err = InitRoot(root, false); err != nil {
		return nil, err
	}
	if err := writeProblem(dir, q, meta); err != nil {
		return nil, err
	}
	if res.Solution, err = writeUserFile(res.SolutionPath, renderStarter(q, meta), opts.Force); err != nil {
		return nil, err
	}
	res.VariantChanged = res.Solution == Preserved && prev != nil && prev.SolutionFile == meta.SolutionFile &&
		(prev.CodeType != meta.CodeType || prev.Framework != meta.Framework || prev.Mode != meta.Mode)
	if _, _, err := writeAgentFiles(dir, renderProblemAgents(meta), opts.Force); err != nil {
		return nil, err
	}
	return res, nil
}

// Preview returns the starter code and metadata that Scaffold would use for a new
// folder, without writing anything.
func Preview(root string, q *strata.Question, opts ScaffoldOptions) (code string, meta *ProblemMeta, err error) {
	root, err = absRoot(root)
	if err != nil {
		return "", nil, err
	}
	if q == nil {
		return "", nil, errors.New("preview: question must not be nil")
	}
	q = normalized(q)
	if meta, _, err = planProblem(filepath.Join(root, dirName(q)), q, opts); err != nil {
		return "", nil, err
	}
	return renderStarter(q, meta), meta, nil
}

// ResetSolution replaces the solution in problemDir with fresh starter code,
// whether or not opts.Force is set, and returns its path. It also refreshes
// problem.md and problem.json so that they match the new solution.
func ResetSolution(problemDir string, q *strata.Question, opts ScaffoldOptions) (string, error) {
	if q == nil {
		return "", errors.New("reset solution: question must not be nil")
	}
	dir, err := filepath.Abs(problemDir)
	if err != nil {
		return "", fmt.Errorf("resolve problem folder: %w", err)
	}
	q = normalized(q)
	meta, _, err := planProblem(dir, q, opts)
	if err != nil {
		return "", err
	}
	if err := writeProblem(dir, q, meta); err != nil {
		return "", err
	}
	path := filepath.Join(dir, meta.SolutionFile)
	if _, err := writeUserFile(path, renderStarter(q, meta), true); err != nil {
		return "", err
	}
	return path, nil
}

// Discover finds the problem folder containing startDir by walking up from it,
// or returns ErrNotInProblem.
func Discover(startDir string) (problemDir string, meta *ProblemMeta, err error) {
	dir, err := filepath.Abs(startDir)
	if err != nil {
		return "", nil, fmt.Errorf("resolve start folder: %w", err)
	}
	for {
		meta, err := readMeta(dir)
		if err == nil {
			return dir, meta, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", nil, err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", nil, ErrNotInProblem
		}
		dir = parent
	}
}

// FindByID finds the folder of a question under root. The error matches
// os.ErrNotExist if the question has not been scaffolded.
func FindByID(root string, questionID int) (problemDir string, meta *ProblemMeta, err error) {
	problems, err := scan(root)
	if err != nil {
		return "", nil, err
	}
	for _, p := range problems {
		if p.meta.QuestionID == questionID {
			return p.dir, p.meta, nil
		}
	}
	return "", nil, fmt.Errorf("question %d in %s: %w", questionID, root, os.ErrNotExist)
}

// ListLocal maps the ID of every question scaffolded under root to its folder.
func ListLocal(root string) (map[int]string, error) {
	problems, err := scan(root)
	if err != nil {
		return nil, err
	}
	dirs := map[int]string{}
	for _, p := range problems {
		if _, seen := dirs[p.meta.QuestionID]; !seen { // agree with FindByID
			dirs[p.meta.QuestionID] = p.dir
		}
	}
	return dirs, nil
}

// ReadSolution returns the current content of the solution file.
func ReadSolution(problemDir string, meta *ProblemMeta) (string, error) {
	if meta == nil {
		return "", errors.New("read solution: metadata must not be nil")
	}
	if err := checkSolutionFile(meta.SolutionFile); err != nil {
		return "", err
	}
	data, err := os.ReadFile(filepath.Join(problemDir, meta.SolutionFile))
	if err != nil {
		return "", fmt.Errorf("read solution: %w", err)
	}
	return string(data), nil
}

type localProblem struct {
	dir  string
	meta *ProblemMeta
}

// scan lists the problem folders directly under root by name. A missing root has
// none. Folders without a readable problem.json are skipped, so that one damaged
// file does not hide the rest; scaffolding the question again repairs it.
func scan(root string) ([]localProblem, error) {
	root, err := absRoot(root)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read workspace: %w", err)
	}
	var problems []localProblem
	for _, e := range entries {
		dir := filepath.Join(root, e.Name())
		if meta, err := readMeta(dir); err == nil {
			problems = append(problems, localProblem{dir, meta})
		}
	}
	return problems, nil
}

// planProblem decides how q is set up in dir, without writing anything. prev is
// the folder's existing metadata, or nil if it has none that can be read.
func planProblem(dir string, q *strata.Question, opts ScaffoldOptions) (meta, prev *ProblemMeta, err error) {
	if q.ID <= 0 {
		return nil, nil, fmt.Errorf("invalid question ID %d", q.ID)
	}
	if prev, err = readMeta(dir); err != nil {
		prev = nil
	}
	if prev != nil {
		if prev.QuestionID != q.ID {
			return nil, nil, fmt.Errorf("%s already holds question %d, not %d", dir, prev.QuestionID, q.ID)
		}
		opts.CodeType = firstNonZero(opts.CodeType, prev.CodeType)
		opts.QuestionType = firstNonZero(opts.QuestionType, prev.QuestionType)
		opts.Framework = firstNonZero(opts.Framework, prev.Framework)
	}

	qtype, err := strata.NormalizeQuestionType(firstNonZero(q.QuestionType, opts.QuestionType, strata.QuestionTypeEducational))
	if err != nil {
		return nil, nil, err
	}
	meta = &ProblemMeta{
		QuestionID:   q.ID,
		Slug:         q.Slug,
		Title:        firstNonZero(oneLine(q.DisplayTitle()), fmt.Sprintf("Question %d", q.ID)),
		QuestionType: qtype,
		Difficulty:   q.Difficulty,
		Mode:         q.Mode,
		Hints:        q.Hints,
		Tests:        q.Tests,
		Datasets:     q.Datasets,
		UpdatedAt:    time.Now().UTC().Truncate(time.Second),
	}
	switch {
	case strata.IsFunctionType(qtype):
		meta.CodeType = strata.CodeTypePython
		meta.Framework = resolveFramework(q, qtype, opts.Framework)
	case qtype == strata.QuestionTypeTechnical:
		return nil, nil, fmt.Errorf("question %d is a concept question, which has no code to write", q.ID)
	default:
		meta.CodeType = firstNonZero(opts.CodeType, strata.CodeTypeSQL)
		if !meta.CodeType.Valid() {
			return nil, nil, fmt.Errorf("invalid code type %d", int(meta.CodeType))
		}
	}
	meta.Language = meta.CodeType.String()
	meta.SolutionFile = solutionStem + meta.CodeType.Extension()
	return meta, prev, nil
}

// resolveFramework returns the framework whose starter code is used for want,
// spelled as the API spells it.
func resolveFramework(q *strata.Question, qtype, want string) string {
	if qtype == strata.QuestionTypeAlgorithm {
		return ""
	}
	code := q.DefaultCode
	if q.Mode == strata.ModeDebug {
		code = q.BuggyCode
	}
	names := slices.Sorted(maps.Keys(code.ByFramework))
	if len(names) == 0 {
		names = q.Frameworks
	}
	if i := slices.IndexFunc(names, func(name string) bool { return strings.EqualFold(name, want) }); i >= 0 {
		return names[i]
	}
	if want != "" || len(names) == 0 {
		return want
	}
	if slices.Contains(names, "numpy") {
		return "numpy"
	}
	return names[0]
}

// writeProblem writes the files in dir that are generated from the question.
func writeProblem(dir string, q *strata.Question, meta *ProblemMeta) error {
	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(metaFile)), 0o755); err != nil {
		return fmt.Errorf("create problem folder: %w", err)
	}
	if err := replaceFile(filepath.Join(dir, ProblemFile), renderProblem(q, meta)); err != nil {
		return err
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(meta); err != nil {
		return fmt.Errorf("marshal problem metadata: %w", err)
	}
	return replaceFile(filepath.Join(dir, metaFile), b.String())
}

func readMeta(dir string) (*ProblemMeta, error) {
	path := filepath.Join(dir, metaFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read problem metadata: %w", err)
	}
	var meta ProblemMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if meta.QuestionID <= 0 {
		return nil, fmt.Errorf("parse %s: missing question_id", path)
	}
	if err := checkSolutionFile(meta.SolutionFile); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return &meta, nil
}

// checkSolutionFile rejects names that lead out of the problem folder, because
// the file's content is sent to StrataScratch.
func checkSolutionFile(name string) error {
	if name == "." || !filepath.IsLocal(name) || filepath.Base(name) != name {
		return fmt.Errorf("invalid solution file name %q", name)
	}
	return nil
}

func writeAgentFiles(dir, agents string, force bool) (agentsStatus, claudeStatus FileStatus, err error) {
	if agentsStatus, err = writeUserFile(filepath.Join(dir, agentsFile), agents, force); err != nil {
		return "", "", err
	}
	claudeStatus, err = writeUserFile(filepath.Join(dir, claudeFile), "@"+agentsFile+"\n", force)
	return agentsStatus, claudeStatus, err
}

// writeUserFile creates a file that the user may go on to edit. An existing file
// is only overwritten if force is set.
func writeUserFile(path, content string, force bool) (FileStatus, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		if !force {
			return Preserved, nil
		}
		return Overwritten, replaceFile(path, content)
	}
	if err != nil {
		return "", fmt.Errorf("create %s: %w", filepath.Base(path), err)
	}
	_, err = f.WriteString(content)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = os.Remove(path) // or the partial file would be preserved from now on
		return "", fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	return Created, nil
}

// replaceFile writes a file atomically, through a symlink if path is one.
func replaceFile(path, content string) error {
	name := filepath.Base(path)
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write %s temp file: %w", name, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("commit %s: %w", name, err)
	}
	return nil
}

func absRoot(root string) (string, error) {
	if root == "" {
		return "", errors.New("workspace path must not be empty")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve workspace path: %w", err)
	}
	return abs, nil
}

// dirName returns a single safe path element for q. API slugs start with the ID.
func dirName(q *strata.Question) string {
	if slug := slugify(q.Slug); slug != "" {
		return slug
	}
	id := strconv.Itoa(q.ID)
	if title := slugify(q.DisplayTitle()); title != "" {
		return id + "-" + title
	}
	return id
}

// slugify lowercases s and replaces each run of characters other than ASCII
// letters, digits and underscores with a dash. The result never contains a path
// separator or a dot.
func slugify(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
			continue
		}
		dash = true
	}
	slug := b.String()
	if len(slug) > maxDirName {
		slug = strings.TrimRight(slug[:maxDirName], "-")
	}
	return slug
}

func firstNonZero[T comparable](values ...T) T {
	var zero T
	for _, v := range values {
		if v != zero {
			return v
		}
	}
	return zero
}
