# {{.Title}}

StrataScratch question {{.QuestionID}}, managed by the `stratachisel` CLI.

- Type: {{.TypeName}}
- Language: {{.Language}}{{if .Framework}} ({{.Framework}}){{end}}
- Question: `problem.md`
- User's solution: `{{.SolutionFile}}`

If the user has since switched language, `.stratachisel/problem.json` has the current
language and solution file name.
{{if .Debug}}
This is a debugging question: the starter code has a bug on purpose, and finding it is the
exercise. Don't say what or where the bug is unless the user explicitly asks for the fix.
{{end}}
{{template "tutor_rules.md"}}
{{template "commands"}}
