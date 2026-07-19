package api

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ErrorResponse struct {
	Error Error `json:"error"`
}

type AcquireAgentRequest struct {
	Tags []string `json:"tags,omitempty"`
}

type AcquireAgentResponse struct {
	LeaseID         string `json:"leaseId"`
	RenewIntervalMS int64  `json:"renewIntervalMs"`
}

type TabInfo struct {
	ID           int    `json:"id"`
	WindowID     int    `json:"windowId"`
	Index        int    `json:"index"`
	URL          string `json:"url"`
	Title        string `json:"title"`
	Active       bool   `json:"active"`
	Pinned       bool   `json:"pinned"`
	Status       string `json:"status"`
	Controllable bool   `json:"controllable"`
}

type ListTabsResponse struct {
	Tabs []TabInfo `json:"tabs"`
}

type CreateTabRequest struct {
	Active bool `json:"active"`
}

type CreateTabResponse struct {
	Tab TabInfo `json:"tab"`
}

type ActionStep struct {
	ID        string         `json:"id,omitempty"`
	Action    string         `json:"action"`
	URL       string         `json:"url,omitempty"`
	Selector  string         `json:"selector,omitempty"`
	Value     string         `json:"value,omitempty"`
	Fields    []ExtractField `json:"fields,omitempty"`
	TimeoutMS int64          `json:"timeoutMs,omitempty"`
}

type ExtractField struct {
	Name      string `json:"name"`
	Selector  string `json:"selector"`
	Attribute string `json:"attribute,omitempty"`
}

type ExecuteActionsRequest struct {
	TimeoutMS int64        `json:"timeoutMs,omitempty"`
	Steps     []ActionStep `json:"steps"`
}

type ExecuteActionsParams struct {
	TabID int `json:"tabId"`
	ExecuteActionsRequest
}

type ActionResult struct {
	ID      string         `json:"id,omitempty"`
	Tab     *TabInfo       `json:"tab,omitempty"`
	Text    *string        `json:"text,omitempty"`
	Extract *ExtractResult `json:"extract,omitempty"`
}

type ExtractResult struct {
	Items []map[string]string `json:"items"`
}

type ActionFailure struct {
	StepIndex int    `json:"stepIndex"`
	StepID    string `json:"stepId,omitempty"`
	Action    string `json:"action"`
	Error     Error  `json:"error"`
}

type ExecuteActionsResponse struct {
	Results []ActionResult `json:"results"`
	Failure *ActionFailure `json:"failure,omitempty"`
}
