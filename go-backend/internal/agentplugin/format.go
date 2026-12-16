package agentplugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// SubagentTools are the built-in tools a plugin agent may list. A tool that
// asks for approval makes the delegation ask once (internal/chat).
var SubagentTools = []string{"kb_search", "load_skill", "Read", "Glob", "Grep", "web_search", "web_fetch", "TodoWrite", "Write", "Edit", "Bash", "code_exec"}

// DefaultSubagentTools are what a plugin agent without a tools list gets:
// reading its own plugin's skills and the chat's workspace.
var DefaultSubagentTools = []string{"load_skill", "Read", "Glob", "Grep"}

const MaxFiles = 128
const MaxFile = 64 << 10
const MaxTotal = 512 << 10

var slug = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

type Manifest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Version     string `json:"version"`
}
type Agent struct {
	Name        string   `yaml:"name" json:"name"`
	Description string   `yaml:"description" json:"description"`
	MaxSteps    *int     `yaml:"max_steps" json:"max_steps"`
	Tools       []string `yaml:"tools" json:"tools"`
	Body        string   `yaml:"-" json:"body"`
	Path        string   `yaml:"-" json:"path"`
}
type Skill struct {
	Definition  string            `yaml:"-" json:"definition,omitempty"`
	Name        string            `yaml:"name" json:"name"`
	Description string            `yaml:"description" json:"description"`
	Body        string            `yaml:"-" json:"body"`
	Files       map[string]string `yaml:"-" json:"files"`
}
type Connector struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}
type Snapshot struct {
	Manifest    Manifest             `json:"manifest"`
	Instruction string               `json:"instruction"`
	Agents      []Agent              `json:"agents"`
	Skills      []Skill              `json:"skills"`
	Connectors  map[string]Connector `json:"connectors"`
	Warnings    []string             `json:"warnings"`
}

func Relevant(path string) bool {
	return path == "plugin.json" || path == ".claude-plugin/plugin.json" || path == "AGENTS.md" || path == ".mcp.json" || strings.HasPrefix(path, "agents/") || strings.HasPrefix(path, "skills/")
}

func strictJSON(src string, dst any) error {
	// Plugin JSON consists only of objects and strings. Reject ambiguous duplicate
	// fields before encoding/json can silently choose one of the values.
	tokens := json.NewDecoder(strings.NewReader(src))
	if err := checkJSONObject(tokens, 0); err != nil {
		return err
	}
	dec := json.NewDecoder(strings.NewReader(src))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("expected one JSON document")
	}
	return nil
}

// manifestJSON reads the three fields Atlas uses and ignores the others a
// Claude Code manifest carries (author, homepage, keywords …). A repeated
// top-level key stays an error: encoding/json would silently pick one.
func manifestJSON(src string, m *Manifest) error {
	dec := json.NewDecoder(strings.NewReader(src))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return errors.New("expected a plugin manifest object")
	}
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		key, _ := tok.(string)
		if seen[strings.ToLower(key)] {
			return errors.New("duplicate plugin JSON key")
		}
		seen[strings.ToLower(key)] = true
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		var dst *string
		switch key {
		case "name":
			dst = &m.Name
		case "description":
			dst = &m.Description
		case "version":
			dst = &m.Version
		}
		if dst != nil {
			if err := json.Unmarshal(raw, dst); err != nil {
				return err
			}
		}
	}
	if _, err := dec.Token(); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("expected one JSON document")
	}
	return nil
}

func checkJSONObject(dec *json.Decoder, depth int) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if value, ok := tok.(string); ok && depth > 0 && !strings.ContainsRune(value, 0) {
		return nil
	}
	if tok != json.Delim('{') || depth > 3 {
		return errors.New("expected a plugin JSON object or text")
	}
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		key, ok := tok.(string)
		if !ok || seen[strings.ToLower(key)] {
			return errors.New("duplicate plugin JSON key")
		}
		seen[strings.ToLower(key)] = true
		if err := checkJSONObject(dec, depth+1); err != nil {
			return err
		}
	}
	_, err = dec.Token()
	return err
}

func markdown(src string, dst any) (string, error) {
	s := strings.ReplaceAll(src, "\r\n", "\n")
	rest, ok := strings.CutPrefix(s, "---\n")
	head, body, end := strings.Cut(rest, "\n---\n")
	if !ok || !end || len(head) > 4096 || strings.TrimSpace(body) == "" {
		return "", errors.New("expected bounded frontmatter and a nonempty body")
	}
	// Keys Atlas does not use (Claude's license, allowed-tools, metadata,
	// model, color …) are ignored, so a skill or agent written for Claude
	// loads as is. A repeated key stays an error, in any letter case, and so
	// does another spelling of a field Atlas reads (`Tools:` would otherwise
	// be ignored and give the default tools) or a YAML merge key.
	var doc yaml.Node
	dec := yaml.NewDecoder(strings.NewReader(head))
	if err := dec.Decode(&doc); err != nil {
		return "", err
	}
	if dec.Decode(new(any)) != io.EOF {
		return "", errors.New("expected one YAML document")
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return "", errors.New("expected a frontmatter mapping")
	}
	fields := doc.Content[0]
	seen := map[string]bool{}
	for i := 0; i+1 < len(fields.Content); i += 2 {
		// An alias or a tagged key (!!binary) would hide the key it stands for
		// from this check.
		if fields.Content[i].Kind != yaml.ScalarNode || fields.Content[i].ShortTag() != "!!str" {
			return "", errors.New("expected plain frontmatter keys")
		}
		raw := fields.Content[i].Value
		key := strings.ToLower(raw)
		if seen[key] || raw == "<<" || slices.Contains(frontmatterFields, key) && raw != key {
			return "", errors.New("duplicate or misspelled frontmatter key")
		}
		seen[key] = true
	}
	if err := fields.Decode(dst); err != nil {
		return "", err
	}
	return body, nil
}

// frontmatterFields are the frontmatter keys Atlas reads, spelled as it reads them.
var frontmatterFields = []string{"name", "description", "max_steps", "tools"}

// UnmarshalYAML reads an agent's frontmatter. Tools is a YAML list or
// Claude's comma-separated string ("Read, Grep"); left out or null it stays
// nil (the default tools), and an empty list or string means none.
func (a *Agent) UnmarshalYAML(n *yaml.Node) error {
	var raw struct {
		Name        string    `yaml:"name"`
		Description string    `yaml:"description"`
		MaxSteps    *int      `yaml:"max_steps"`
		Tools       yaml.Node `yaml:"tools"`
	}
	if err := n.Decode(&raw); err != nil {
		return err
	}
	a.Name, a.Description, a.MaxSteps, a.Tools = raw.Name, raw.Description, raw.MaxSteps, nil
	switch t := &raw.Tools; {
	case t.Kind == 0 || t.ShortTag() == "!!null":
	case t.Kind == yaml.ScalarNode && t.ShortTag() == "!!str":
		a.Tools = []string{}
		for _, name := range strings.Split(t.Value, ",") {
			if name = strings.TrimSpace(name); name != "" {
				a.Tools = append(a.Tools, name)
			}
		}
	default:
		return t.Decode(&a.Tools)
	}
	return nil
}

// MaxDescription is the longest agent, skill or connector description in
// runes: the Agent Skills limit, so a skill written for Claude loads as is.
const MaxDescription = 1024

func metadata(name, desc string) bool {
	return slug.MatchString(name) && strings.TrimSpace(desc) != "" && !strings.ContainsRune(desc, 0) && utf8.RuneCountInString(desc) <= MaxDescription
}

func Parse(files map[string]string) (Snapshot, error) {
	s := Snapshot{Agents: []Agent{}, Skills: []Skill{}, Connectors: map[string]Connector{}, Warnings: []string{}}
	total := 0
	resources := map[string]map[string]string{}
	seen := map[string]bool{}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		body := files[p]
		total += len(body)
		if !fs.ValidPath(p) || len(p) > 240 || strings.ContainsAny(p, "\\\x00") || len(files) > MaxFiles || len(body) > MaxFile || total > MaxTotal || !utf8.ValidString(body) || strings.ContainsRune(body, 0) {
			return s, errors.New("invalid plugin file or size limit exceeded")
		}
		parts := strings.Split(p, "/")
		switch {
		case p == "AGENTS.md":
			s.Instruction = body
		case p == "plugin.json" || p == ".claude-plugin/plugin.json":
			if p == ".claude-plugin/plugin.json" {
				if _, ok := files["plugin.json"]; ok {
					s.Warnings = append(s.Warnings, "plugin.json takes precedence over .claude-plugin/plugin.json")
					continue
				}
			}
			if manifestJSON(body, &s.Manifest) != nil || strings.TrimSpace(s.Manifest.Name) == "" || utf8.RuneCountInString(s.Manifest.Name) > 100 || utf8.RuneCountInString(s.Manifest.Version) > 100 || utf8.RuneCountInString(s.Manifest.Description) > 1000 {
				return s, errors.New("invalid plugin manifest")
			}
		case p == ".mcp.json":
			var m struct {
				Servers map[string]Connector `json:"mcpServers"`
			}
			if strictJSON(body, &m) != nil || m.Servers == nil || len(m.Servers) > 8 {
				return s, errors.New("invalid .mcp.json")
			}
			for name, c := range m.Servers {
				if !slug.MatchString(name) || c.Type != "http" || !ValidURL(c.URL) {
					return s, errors.New("expected a named HTTPS MCP connector")
				}
			}
			s.Connectors = m.Servers
		case parts[0] == "agents":
			var a Agent
			if len(parts) != 2 || !strings.HasSuffix(p, ".md") {
				return s, errors.New("expected agents/*.md")
			}
			b, err := markdown(body, &a)
			if err != nil || !metadata(a.Name, a.Description) || seen["agent/"+a.Name] || a.MaxSteps != nil && (*a.MaxSteps < 1 || *a.MaxSteps > 1000) || len(s.Agents) >= 16 {
				return s, fmt.Errorf("invalid agent %s", p)
			}
			for _, tool := range a.Tools {
				if !slices.Contains(SubagentTools, tool) {
					return s, fmt.Errorf("unsupported subagent tool in %s", p)
				}
			}
			seen["agent/"+a.Name] = true
			a.Path = p
			a.Body = b
			s.Agents = append(s.Agents, a)
		case parts[0] == "skills":
			if len(parts) < 3 || !slug.MatchString(parts[1]) {
				return s, errors.New("invalid skill path")
			}
			if len(parts) == 3 && parts[2] == "SKILL.md" {
				var skill Skill
				b, err := markdown(body, &skill)
				if err != nil || !metadata(skill.Name, skill.Description) || skill.Name != parts[1] || len(s.Skills) >= 32 {
					return s, fmt.Errorf("invalid skill %s", p)
				}
				skill.Body = b
				skill.Definition = body
				s.Skills = append(s.Skills, skill)
			} else {
				if resources[parts[1]] == nil {
					resources[parts[1]] = map[string]string{}
				}
				resources[parts[1]][strings.Join(parts[2:], "/")] = body
			}
		}
	}
	for i := range s.Skills {
		skill := &s.Skills[i]
		skill.Files = resources[skill.Name]
		if skill.Files == nil {
			skill.Files = map[string]string{}
		}
		delete(resources, skill.Name)
	}
	if len(resources) > 0 {
		return s, errors.New("missing SKILL.md for skill resources")
	}
	if len(s.Agents)+len(s.Skills)+len(s.Connectors) == 0 && strings.TrimSpace(s.Instruction) == "" {
		return s, errors.New("empty plugin")
	}
	return s, nil
}
