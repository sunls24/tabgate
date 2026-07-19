package tabgate

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"tabgate/internal/api"
)

const maxExecutionDuration = 5 * time.Minute
const maxExecutionSteps = 32

type Action struct {
	step api.ActionStep
}

type ExtractField struct {
	field api.ExtractField
}

func Navigate(url string) Action {
	return Action{step: api.ActionStep{Action: "navigate", URL: url}}
}

func Click(selector string) Action {
	return Action{step: api.ActionStep{Action: "click", Selector: selector}}
}

func Fill(selector, value string) Action {
	return Action{step: api.ActionStep{Action: "fill", Selector: selector, Value: value}}
}

func ReadText(selector string) Action {
	return Action{step: api.ActionStep{Action: "text", Selector: selector}}
}

func TextField(name, selector string) ExtractField {
	return ExtractField{field: api.ExtractField{Name: name, Selector: selector}}
}

func AttrField(name, selector, attribute string) ExtractField {
	return ExtractField{
		field: api.ExtractField{Name: name, Selector: selector, Attribute: attribute},
	}
}

func ExtractAll(selector string, fields ...ExtractField) Action {
	apiFields := make([]api.ExtractField, len(fields))
	for index, field := range fields {
		apiFields[index] = field.field
	}
	return Action{
		step: api.ActionStep{
			Action:   "extract",
			Selector: selector,
			Fields:   apiFields,
		},
	}
}

func (a Action) WithID(id string) Action {
	a.step.ID = id
	return a
}

func (a Action) WithTimeout(timeout time.Duration) Action {
	a.step.TimeoutMS = timeout.Milliseconds()
	if timeout > 0 && a.step.TimeoutMS == 0 {
		a.step.TimeoutMS = 1
	}
	return a
}

type ActionResult struct {
	ID      string
	Tab     *TabInfo
	Text    *string
	Extract []ExtractedItem
}

type ExtractedItem map[string]string

type ExecutionFailure struct {
	StepIndex int
	StepID    string
	Action    string
	Cause     *Error
}

type ExecutionError struct {
	Failure ExecutionFailure
}

func (e *ExecutionError) Error() string {
	step := e.Failure.StepID
	if step == "" {
		step = fmt.Sprintf("%d", e.Failure.StepIndex)
	}
	return fmt.Sprintf("action %s at step %s failed: %v", e.Failure.Action, step, e.Failure.Cause)
}

func (e *ExecutionError) Unwrap() error {
	return e.Failure.Cause
}

func (t *Tab) Run(ctx context.Context, actions ...Action) ([]ActionResult, error) {
	if err := t.agent.ensureOpen(); err != nil {
		return nil, err
	}
	if len(actions) == 0 {
		return nil, fmt.Errorf("%w: at least one action is required", ErrInvalidArgument)
	}
	if len(actions) > maxExecutionSteps {
		return nil, fmt.Errorf(
			"%w: at most %d actions are allowed",
			ErrInvalidArgument,
			maxExecutionSteps,
		)
	}

	steps := make([]api.ActionStep, len(actions))
	for index, action := range actions {
		steps[index] = action.step
	}
	request := api.ExecuteActionsRequest{
		TimeoutMS: contextTimeoutMS(ctx),
		Steps:     steps,
	}
	var response api.ExecuteActionsResponse
	if err := t.agent.client.do(
		ctx,
		http.MethodPost,
		t.tabPath()+"/actions",
		request,
		&response,
	); err != nil {
		return nil, err
	}

	results := actionResultsFromAPI(response.Results)
	if response.Failure != nil {
		return results, &ExecutionError{
			Failure: executionFailureFromAPI(*response.Failure),
		}
	}
	return results, nil
}

func (t *Tab) Navigate(ctx context.Context, targetURL string) (*TabInfo, error) {
	result, err := t.Run(ctx, Navigate(targetURL))
	if err != nil {
		return nil, err
	}
	action, err := firstActionResult(result, "page.navigate")
	if err != nil {
		return nil, err
	}
	if action.Tab == nil {
		return nil, errors.New("page.navigate returned no tab")
	}
	return action.Tab, nil
}

func (t *Tab) Click(ctx context.Context, selector string) error {
	_, err := t.Run(ctx, Click(selector))
	return err
}

func (t *Tab) Fill(ctx context.Context, selector, value string) error {
	_, err := t.Run(ctx, Fill(selector, value))
	return err
}

func (t *Tab) Text(ctx context.Context, selector string) (string, error) {
	result, err := t.Run(ctx, ReadText(selector))
	if err != nil {
		return "", err
	}
	action, err := firstActionResult(result, "page.text")
	if err != nil {
		return "", err
	}
	if action.Text == nil {
		return "", fmt.Errorf("page.text returned no text")
	}
	return *action.Text, nil
}

func (t *Tab) ExtractAll(
	ctx context.Context,
	selector string,
	fields ...ExtractField,
) ([]ExtractedItem, error) {
	result, err := t.Run(ctx, ExtractAll(selector, fields...))
	if err != nil {
		return nil, err
	}
	action, err := firstActionResult(result, "page.extract")
	if err != nil {
		return nil, err
	}
	if action.Extract == nil {
		return nil, fmt.Errorf("page.extract returned no extract result")
	}
	return action.Extract, nil
}

func firstActionResult(results []ActionResult, operation string) (*ActionResult, error) {
	if len(results) == 0 {
		return nil, fmt.Errorf("%s returned no result", operation)
	}
	return &results[0], nil
}

func contextTimeoutMS(ctx context.Context) int64 {
	deadline, ok := ctx.Deadline()
	if !ok {
		return 0
	}
	remaining := time.Until(deadline)
	if remaining > maxExecutionDuration {
		remaining = maxExecutionDuration
	}
	if remaining < time.Millisecond {
		return 1
	}
	return remaining.Milliseconds()
}

func actionResultsFromAPI(values []api.ActionResult) []ActionResult {
	results := make([]ActionResult, len(values))
	for index, action := range values {
		results[index] = actionResultFromAPI(action)
	}
	return results
}

func executionFailureFromAPI(failure api.ActionFailure) ExecutionFailure {
	return ExecutionFailure{
		StepIndex: failure.StepIndex,
		StepID:    failure.StepID,
		Action:    failure.Action,
		Cause: &Error{
			Code:    failure.Error.Code,
			Message: failure.Error.Message,
		},
	}
}

func actionResultFromAPI(result api.ActionResult) ActionResult {
	action := ActionResult{
		ID:   result.ID,
		Text: result.Text,
	}
	if result.Tab != nil {
		tab := tabInfoFromAPI(*result.Tab)
		action.Tab = &tab
	}
	if result.Extract != nil {
		items := make([]ExtractedItem, len(result.Extract.Items))
		for index, item := range result.Extract.Items {
			items[index] = ExtractedItem(item)
		}
		action.Extract = items
	}
	return action
}
