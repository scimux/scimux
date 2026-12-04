package app

const genieContextLimit = 8000

type genieContextInput struct {
	Kind string `json:"kind"`
	Note string `json:"note,omitempty"`
	Section string `json:"section,omitempty"`
	Chat string `json:"chat,omitempty"`
	Text string `json:"text"`
}

func frameGenieContext(request string, context genieContextInput) string { return request }
