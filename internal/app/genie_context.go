package app

import "strings"

const genieContextLimit = 8000

type genieContextInput struct {
	Kind    string `json:"kind"`
	Note    string `json:"note,omitempty"`
	Section string `json:"section,omitempty"`
	Chat    string `json:"chat,omitempty"`
	Text    string `json:"text"`
}

func frameGenieContext(request string, context genieContextInput) string {
	if context.Text == "" {
		return request
	}
	text := []rune(context.Text)
	if len(text) > genieContextLimit {
		text = text[:genieContextLimit]
	}
	var source string
	switch context.Kind {
	case "selection":
		source = "selection from note " + quoteGenieContext(context.Note) + ", section " + quoteGenieContext(context.Section)
	case "section":
		source = "section from note " + quoteGenieContext(context.Note) + ", section " + quoteGenieContext(context.Section)
	case "message":
		source = "message from chat " + quoteGenieContext(context.Chat)
	case "draft":
		source = "composer draft"
	default:
		source = "provided text"
	}
	return "Context (" + source + "): " + string(text) + "\n\nRequest: " + request
}

func quoteGenieContext(value string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(value, "\\", "\\\\"), "'", "\\'") + "'"
}
