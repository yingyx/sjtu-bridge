package contracts

import "encoding/json"

func MailWriteCapability(id, account string, resources []string, view string, limit int) (Capability, bool) {
	c, ok := PersonalMetadata(id)
	r, known := MailWriteRules(id)
	if !ok || !known || !mailWriteAccount.MatchString(account) || !r.ValidGrant(view, limit, resources) {
		return Capability{}, false
	}
	var schema map[string]any
	_ = json.Unmarshal(MailWriteInputSchema(id), &schema)
	p := schema["properties"].(map[string]any)
	p["account_ref"].(map[string]any)["enum"] = []string{account}
	p["resource_ref"].(map[string]any)["enum"] = resources
	c.InputSchema, _ = json.Marshal(schema)
	c.OutputSchema = MailWriteOutputSchema()
	c.Authorized = true
	return c, true
}
