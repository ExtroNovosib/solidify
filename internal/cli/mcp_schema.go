package cli

import (
	"slices"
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
	{"get_finding", "Explain a fingerprint in a named report or the latest in-memory review.", []string{"fingerprint"}, []string{"report", "reportId"}},
	{"get_related_findings", "Return groups and supporting findings for a fingerprint.", []string{"fingerprint"}, []string{"report", "reportId"}},
	{"get_interface_usage", "Inspect consumers, signatures and implementations of a named interface.", []string{"name"}, nil},
	{"suggest_refactoring", "Return deterministic guidance, constraints, exceptions and tests for a finding.", []string{"fingerprint"}, []string{"report", "reportId"}},
	{"verify_changes", "Compare the workspace with a full saved snapshot. Behavior tests are separate.", []string{"before"}, []string{"focus"}},
}

var mcpEnums = map[string][]string{
	"kind": {"symbol", "interface", "constructor", "package"},
	"mode": {"changed", "new", "impact"},
}

func mcpTools() []mcpObject {
	var tools []mcpObject
	for _, tool := range mcpCatalog {
		properties := mcpObject{}
		for _, key := range slices.Concat(tool.required, tool.optional) {
			prop := mcpObject{"type": "string", "minLength": 1}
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
			if strings.TrimSpace(value) == "" || strings.ContainsAny(value, "\x00\r\n") || (!slices.Contains(tool.required, key) && !slices.Contains(tool.optional, key)) {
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
