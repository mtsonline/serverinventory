package scim

const (
	schemaUser  = "urn:ietf:params:scim:schemas:core:2.0:User"
	schemaGroup = "urn:ietf:params:scim:schemas:core:2.0:Group"
	schemaMeta  = "urn:ietf:params:scim:schemas:core:2.0:"
	schemaMsg   = "urn:ietf:params:scim:api:messages:2.0:"
)

type object = map[string]any

// attribute describes an attribute (RFC 7643, 7).
func attribute(name, kind, about string, more object) object {
	a := object{"name": name, "type": kind, "multiValued": false, "description": about, "required": false, "mutability": "readWrite", "returned": "default"}
	if kind == "string" || kind == "reference" {
		a["caseExact"], a["uniqueness"] = false, "none"
	}
	for k, v := range more {
		a[k] = v
	}
	return a
}

// The schemas name exactly what this app keeps. Everything else a provider
// sends is accepted and left out.
func (s *Service) schemas() []object {
	schema := func(id, name, about string, attrs ...object) object {
		return object{"schemas": []string{schemaMeta + "Schema"}, "id": id, "name": name, "description": about, "attributes": attrs,
			"meta": object{"resourceType": "Schema", "location": s.base() + "/Schemas/" + id}}
	}
	external := attribute("externalId", "string", "Identifier of the provider", object{"caseExact": true})
	fixed := func(m object) object {
		m["mutability"] = "readOnly"
		return m
	}
	return []object{
		schema(schemaUser, "User", "Account",
			external,
			attribute("userName", "string", "Unique name of the person at the provider", object{"required": true, "uniqueness": "server"}),
			attribute("displayName", "string", "Name that is shown; without it the parts of name are used", nil),
			attribute("name", "complex", "Parts of the name", object{"subAttributes": []object{
				attribute("formatted", "string", "Full name", nil), attribute("givenName", "string", "First name", nil), attribute("familyName", "string", "Last name", nil)}}),
			attribute("emails", "complex", "One address is kept: the primary one, else the one of type work, else the first. Without any, userName must be an address.", object{"multiValued": true, "subAttributes": []object{
				attribute("value", "string", "Address, unique in this app", object{"uniqueness": "server"}), attribute("type", "string", "Kind of the address, e.g. work", nil), attribute("primary", "boolean", "Always true for the address that is kept", nil)}}),
			attribute("active", "boolean", "false: the account is disabled. An account an administrator has disabled stays disabled.", nil),
			attribute("groups", "complex", "Groups of the provider the person is in", fixed(object{"multiValued": true, "subAttributes": []object{
				attribute("value", "string", "id of the group", fixed(object{"caseExact": true})), attribute("$ref", "reference", "Address of the group", fixed(object{"referenceTypes": []string{"Group"}})), attribute("display", "string", "Name of the group", fixed(object{}))}})),
		),
		schema(schemaGroup, "Group", "Group; its roles are given in the administration of this app",
			external,
			attribute("displayName", "string", "Name, unique in this app", object{"required": true, "uniqueness": "server"}),
			attribute("members", "complex", "People in the group (no groups)", object{"multiValued": true, "subAttributes": []object{
				attribute("value", "string", "id of the person", object{"mutability": "immutable", "caseExact": true}), attribute("$ref", "reference", "Address of the person", fixed(object{"referenceTypes": []string{"User"}})),
				attribute("display", "string", "Name of the person", fixed(object{})), attribute("type", "string", "Always User", object{"mutability": "immutable", "canonicalValues": []string{"User"}})}}),
		),
	}
}

func (s *Service) resourceTypes() []object {
	kind := func(name, schema string) object {
		return object{"schemas": []string{schemaMeta + "ResourceType"}, "id": name, "name": name, "endpoint": "/" + name + "s", "schema": schema,
			"meta": object{"resourceType": "ResourceType", "location": s.base() + "/ResourceTypes/" + name}}
	}
	return []object{kind("User", schemaUser), kind("Group", schemaGroup)}
}

func (s *Service) config() object {
	no := object{"supported": false}
	return object{"schemas": []string{schemaMeta + "ServiceProviderConfig"}, "patch": object{"supported": true},
		"bulk": object{"supported": false, "maxOperations": 0, "maxPayloadSize": 0}, "filter": object{"supported": true, "maxResults": maxCount},
		"changePassword": no, "sort": no, "etag": no,
		"authenticationSchemes": []object{{"type": "oauthbearertoken", "name": "Bearer token", "description": "Token from the administration of this app, in the header Authorization", "primary": true}},
		"meta":                  object{"resourceType": "ServiceProviderConfig", "location": s.base() + "/ServiceProviderConfig"}}
}

func (s *Service) meta(kind, id string, created, updated string) object {
	return object{"resourceType": kind, "created": created, "lastModified": updated, "location": s.base() + "/" + kind + "s/" + id}
}

const stamp = "2006-01-02T15:04:05.000Z"

// put leaves out empty texts: an attribute without a value does not exist.
func put(m object, name, v string) {
	if v != "" {
		m[name] = v
	}
}

func (s *Service) userOut(u user) object {
	kind, _ := u.email("emails.type").(string)
	for i := range u.Groups {
		u.Groups[i].Ref = s.base() + "/Groups/" + u.Groups[i].Value
	}
	out := object{"schemas": []string{schemaUser}, "id": u.ID, "userName": u.UserName, "active": u.Active,
		"emails": []object{{"value": u.Email, "type": kind, "primary": true}}, "groups": u.Groups,
		"meta": s.meta("User", u.ID, u.Created.UTC().Format(stamp), u.Updated.UTC().Format(stamp))}
	put(out, "externalId", u.ExternalID)
	put(out, "displayName", u.DisplayName)
	name := object{}
	put(name, "formatted", u.Formatted)
	put(name, "givenName", u.Given)
	put(name, "familyName", u.Family)
	if len(name) > 0 {
		out["name"] = name
	}
	return out
}

func (s *Service) groupOut(g group, members bool) object {
	out := object{"schemas": []string{schemaGroup}, "id": g.ID, "displayName": g.Name,
		"meta": s.meta("Group", g.ID, g.Created.UTC().Format(stamp), g.Updated.UTC().Format(stamp))}
	put(out, "externalId", g.ExternalID)
	if members {
		for i := range g.Members {
			g.Members[i].Ref = s.base() + "/Users/" + g.Members[i].Value
		}
		out["members"] = g.Members
	}
	return out
}
