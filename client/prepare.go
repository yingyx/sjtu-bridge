package client

import (
	"context"
	"encoding/json"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/yingyx/sjtu-bridge/contracts"
)

// FindCapabilities filters a fresh application-scoped catalog. It never
// substitutes the static catalog when the application has lost its connection.
func (c *Client) FindCapabilities(ctx context.Context, f contracts.CapabilityFilter) ([]contracts.Capability, error) {
	caps, err := c.Capabilities(ctx)
	if err != nil {
		return nil, err
	}
	return contracts.FilterCapabilities(caps, f)
}

// PrepareReads performs one discovery for a batch. It fills only fixed
// authorization fields and the granted page size, never a choice among
// multiple courses/resources, a business object ID or a write parameter.
// A prepared query is ordinary data, not authority. Invoke always rechecks it.
func (c *Client) PrepareReads(ctx context.Context, requests []contracts.Invocation) ([]contracts.Invocation, error) {
	caps, err := c.Capabilities(ctx)
	if err != nil {
		return nil, err
	}
	return BindReads(caps, requests)
}

// BindReads allows an app to use its own discovery snapshot, e.g. one used
// to display a course picker. It neither executes requests nor retains data.
func BindReads(caps []contracts.Capability, requests []contracts.Invocation) ([]contracts.Invocation, error) {
	if len(requests) < 1 || len(requests) > 32 {
		return nil, contracts.Fail("INVALID_ARGUMENT", "Prepare 1-32 read queries")
	}
	byID := make(map[string]contracts.Capability, len(caps))
	for _, c := range caps {
		byID[c.ID] = c
	}
	out := make([]contracts.Invocation, 0, len(requests))
	for _, q := range requests {
		c, ok := byID[q.Capability]
		if !ok || !c.Authorized || !c.IsReadOnly() || c.Delivery != contracts.QueryDelivery {
			return nil, contracts.Fail("PERMISSION_DENIED", "A requested read is unavailable for this connection")
		}
		input, err := readInput(q)
		if err != nil {
			return nil, err
		}
		var schema jsonschema.Schema
		if json.Unmarshal(c.InputSchema, &schema) != nil || schema.Properties == nil {
			return nil, contracts.Fail("RESPONSE_INCOMPLETE", "Invalid read schema")
		}
		for _, key := range schema.Required {
			if _, exists := input[key]; exists {
				continue
			}
			switch key {
			case "account_ref", "course_ref", "resource_ref", "view", "limit":
			default:
				continue
			}
			p := schema.Properties[key]
			if p == nil {
				return nil, contracts.Fail("RESPONSE_INCOMPLETE", "Required field missing from schema")
			}
			var value any
			switch {
			case p.Const != nil:
				value = *p.Const
			case len(p.Enum) == 1:
				value = p.Enum[0]
			case key == "limit" && p.Maximum != nil:
				value = *p.Maximum
			default:
				return nil, contracts.Fail("SELECTION_REQUIRED", "Choose "+key+" explicitly from the authorized input schema for "+c.ID)
			}
			input[key], _ = json.Marshal(value)
		}
		inv, err := Query(c.ID, input)
		if err != nil {
			return nil, err
		}
		rules, err := schema.Resolve(nil)
		if err != nil {
			return nil, contracts.Fail("RESPONSE_INCOMPLETE", "Invalid read schema")
		}
		var value any
		if json.Unmarshal(inv.Input, &value) != nil || rules.Validate(value) != nil {
			return nil, contracts.Fail("INVALID_ARGUMENT", "Input does not match the authorized schema for "+c.ID)
		}
		out = append(out, inv)
	}
	return out, nil
}
