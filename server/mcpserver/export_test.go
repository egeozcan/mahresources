package mcpserver

// Exports for the external test package, which cannot reach unexported names
// (and, importing server, cannot be an internal test: server imports mcpserver).

// GuardDestructiveArgs runs a destructive call's arguments through the guards
// runOp applies before it hashes them, and returns the hash.
func GuardDestructiveArgs(op *Operation, args map[string]any) (string, error) {
	args, err := canonicalArgs(op, args)
	if err != nil {
		return "", err
	}
	if err := refuseInexpressible(op, args); err != nil {
		return "", err
	}
	if err := refuseUnpinnedSelection(op, args); err != nil {
		return "", err
	}
	if err := refuseBodyShadowing(op, args); err != nil {
		return "", err
	}
	return hashArgs(args)
}

// AppToolDescriptions maps each note app tool to its description.
func AppToolDescriptions() map[string]string {
	out := map[string]string{}
	for _, s := range appToolSpecs() {
		out[s.name] = s.description
	}
	return out
}

// AppToolOperations maps each note app tool to the operation it wraps.
func AppToolOperations() map[string]string {
	out := map[string]string{}
	for _, s := range appToolSpecs() {
		out[s.name] = s.opID
	}
	return out
}

// AllToolNames lists every tool name the server registers, duplicates kept.
func AllToolNames(c *Catalog) ([]string, error) {
	named, err := buildNamedTools(c)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, t := range named {
		out = append(out, t.tool.Name)
	}
	for _, t := range genericTools() {
		out = append(out, t.Name)
	}
	return out, nil
}

// NamedToolOperation is the operation a pass-through or note app tool wraps.
func NamedToolOperation(name string) (string, bool) {
	for _, p := range passThroughTools {
		if p.name == name {
			return p.opID, true
		}
	}
	for _, s := range appToolSpecs() {
		if s.name == name {
			return s.opID, true
		}
	}
	return "", false
}

// EffectiveSafety is the class a call's arguments give op.
func EffectiveSafety(op *Operation, args map[string]any) Safety { return effectiveSafety(op, args) }
