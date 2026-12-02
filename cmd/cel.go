package cmd

import "fmt"

// validateCELExpressionObject validates the API's CEL condition object,
// {"expression":"<CEL>"}, and leaves it unchanged. It is the one shape used by
// condition oneofs with a CEL arm; callers own the field's JSON spelling and
// any exclusivity with sibling conditions.
func validateCELExpressionObject(owner string, value any) error {
	cel, ok := value.(map[string]any)
	if !ok {
		return &usageError{fmt.Errorf("%s must be a JSON object with an expression string, e.g. {\"expression\":\"<CEL>\"}", owner)}
	}
	for nestedKey := range cel {
		if !isFieldSpelling(nestedKey, "expression") {
			return &usageError{fmt.Errorf("%s contains unsupported field %q", owner, nestedKey)}
		}
	}
	exprValue, exprKey, err := bodyField(cel, "expression")
	if err != nil {
		return err
	}
	if exprValue == nil {
		return &usageError{fmt.Errorf("%s.expression is required: it carries the CEL condition", owner)}
	}
	expression, ok := exprValue.(string)
	if !ok {
		return &usageError{fmt.Errorf("%s.%s must be a JSON string", owner, exprKey)}
	}
	if !hasVisibleRune(expression) {
		return &usageError{fmt.Errorf("%s.%s must not be blank", owner, exprKey)}
	}
	return nil
}
