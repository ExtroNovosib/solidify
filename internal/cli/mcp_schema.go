package cli

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

// Discovery and call validation share the same allowlist. No tool accepts
// arbitrary CLI flags, package targets or executable names.
type mcpTool struct {
	name, description  string
	required, optional []string
}

var mcpCatalog = []mcpTool{
	{"get_architecture_context", "Inspect the workspace or select a declaration with kind and name.", nil, []string{"kind", "name"}},
	{"check_changes", "Review changed packages, new findings, or impact since a Git revision.", []string{"mode", "from"}, nil},
	{"get_finding", "Explain a fingerprint in a named report or a live review.", []string{"fingerprint"}, []string{"report", "reportId"}},
	{"get_related_findings", "Return groups and supporting findings for a fingerprint.", []string{"fingerprint"}, []string{"report", "reportId"}},
	{"get_interface_usage", "Inspect consumers, signatures and implementations of a named interface.", []string{"name"}, nil},
	{"suggest_refactoring", "Return deterministic guidance, constraints, exceptions and tests for a finding.", []string{"fingerprint"}, []string{"report", "reportId"}},
	{"verify_changes", "Compare the workspace with a full saved snapshot. Behavior tests are separate.", []string{"before"}, []string{"focus"}},
	{"begin_review", "Capture local changes in a private, immutable review session.", nil, []string{"from"}},
	{"review_changes", "Compare edits with the starting tree or since previous. Tests are separate.", []string{"sessionId"}, []string{"focus"}},
	{"review_symbol", "Inspect a declaration in the current review and check workspace risks.", []string{"sessionId", "symbol"}, nil},
	{"compare_candidates", "Compare isolated workspace-relative patch files against a review snapshot.", []string{"sessionId", "candidates"}, []string{"focus"}},
	{"finish_review", "Report verification, Git impact and full check. Close the session after delivery.", []string{"sessionId"}, []string{"focus", "changeScope", "enforceChanges"}},
	{"plan_change", "Plan an operation on a symbol or file and line.", []string{"operation"}, []string{"symbol", "file", "line"}},
	{"get_edit_context", "Find consumers, dependencies, tests and risks for one declaration.", nil, []string{"symbol", "file", "line"}},
	{"find_similar_implementations", "Rank implementations with matching contracts and explain differences.", nil, []string{"symbol", "file", "line", "includeVendor", "includeGenerated"}},
	{"get_architecture_rules", "Resolve policy and coverage for a package or declaration.", nil, []string{"symbol", "file", "line", "package"}},
	{"get_blast_radius", "Trace direct and indirect callers with supporting paths.", nil, []string{"symbol", "file", "line"}},
	{"get_affected_tests", "Select tests by Git revision, review session, symbol or file. Never runs tests.", nil, []string{"symbol", "file", "line", "from", "sessionId"}},
}

var mcpEnums = map[string][]string{
	"kind":      {"symbol", "interface", "constructor", "package"},
	"mode":      {"changed", "new", "impact"},
	"view":      {"summary", "detail", "full"},
	"operation": {"modify_signature", "add_method", "remove_method", "split_interface", "extract_type", "extract_method", "move_symbol", "replace_dependency", "introduce_interface", "change_implementation"},
}

var pageKeys = []string{"view", "sections", "limit", "maxBytes", "maxTokens", "cursor", "since"}

func parameterKind(key string) string {
	switch key {
	case "maxTokens", "maxBytes", "limit", "line":
		return "integer"
	case "sections", "candidates", "enforceChanges":
		return "array"
	case "includeVendor", "includeGenerated":
		return "boolean"
	default:
		return "string"
	}
}

func parseMCPArgs(raw json.RawMessage) (map[string]string, bool) {
	var input map[string]json.RawMessage
	if raw != nil && (json.Unmarshal(raw, &input) != nil || input == nil) {
		return nil, false
	}
	args := make(map[string]string, len(input))
	for key, v := range input {
		switch parameterKind(key) {
		case "array":
			var values []string
			if json.Unmarshal(v, &values) != nil || len(values) == 0 {
				return nil, false
			}
			for _, s := range values {
				if strings.TrimSpace(s) == "" || strings.ContainsAny(s, "\x00\r\n") {
					return nil, false
				}
			}
			if key == "candidates" {
				data, _ := json.Marshal(values)
				args[key] = string(data)
			} else {
				args[key] = strings.Join(values, ",")
			}
		case "integer":
			n, err := strconv.Atoi(string(v))
			if err != nil || n < 1 {
				return nil, false
			}
			args[key] = string(v)
		case "boolean":
			if string(v) != "true" && string(v) != "false" {
				return nil, false
			}
			args[key] = string(v)
		default:
			var s string
			if json.Unmarshal(v, &s) != nil {
				return nil, false
			}
			args[key] = s
		}
	}
	return args, true
}

func mcpTools() []mcpObject {
	var tools []mcpObject
	for _, tool := range mcpCatalog {
		properties := mcpObject{}
		for _, key := range slices.Concat(tool.required, tool.optional, pageKeys) {
			prop := mcpObject{"type": "string", "minLength": 1}
			switch parameterKind(key) {
			case "integer":
				prop = mcpObject{"type": "integer", "minimum": 1}
			case "boolean":
				prop = mcpObject{"type": "boolean"}
			case "array":
				prop = mcpObject{"type": "array", "minItems": 1, "items": mcpObject{"type": "string", "minLength": 1}}
			}
			if values := mcpEnums[key]; values != nil {
				prop["enum"] = values
			}
			switch key {
			case "report":
				prop["description"] = "Root-relative saved agent report. Supply either report or reportId."
			case "reportId":
				prop["description"] = "Session handle returned by check_changes (changed/new)."
			case "before":
				prop["description"] = "Root-relative file created by solidlint snapshot."
			}
			properties[key] = prop
		}
		schema := mcpObject{"type": "object", "properties": properties, "additionalProperties": false}
		if len(tool.required) > 0 {
			schema["required"] = tool.required
		}
		if properties["report"] != nil {
			schema["oneOf"] = []mcpObject{{"required": []string{"report"}}, {"required": []string{"reportId"}}}
		}
		if properties["kind"] != nil {
			schema["dependentRequired"] = mcpObject{"kind": []string{"name"}, "name": []string{"kind"}}
		}
		tools = append(tools, mcpObject{"name": tool.name, "description": tool.description, "inputSchema": schema, "annotations": mcpObject{"readOnlyHint": true}})
	}
	return tools
}

func validMCPCall(name string, args map[string]string) bool {
	for _, tool := range mcpCatalog {
		if tool.name != name {
			continue
		}
		for _, key := range tool.required {
			if args[key] == "" {
				return false
			}
		}
		for key, value := range args {
			if strings.TrimSpace(value) == "" || strings.ContainsAny(value, "\x00\r\n") || (!slices.Contains(tool.required, key) && !slices.Contains(tool.optional, key) && !slices.Contains(pageKeys, key)) {
				return false
			}
			if values := mcpEnums[key]; values != nil && !slices.Contains(values, value) {
				return false
			}
		}
		if slices.Contains(tool.optional, "report") {
			return (args["report"] == "") != (args["reportId"] == "")
		}
		if name == "get_architecture_context" {
			return (args["kind"] == "") == (args["name"] == "")
		}
		return true
	}
	return false
}
