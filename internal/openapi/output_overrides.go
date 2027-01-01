// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package openapi

import "maps"

// outputOverride widens the type of one component property, or of a whole
// component, in output schemas only, where Arcane is known to send another
// JSON type than its document declares. Input schemas keep the declared type.
type outputOverride struct {
	// Property is empty for the component itself, wherever it is referred
	// to: the entries of an array or a map have no property of their own.
	Component, Property string
	// Types replaces the type, the declared one first (relaxSchema adds
	// null and drops the format). The keywords the document has for the
	// declared type stay, and say nothing of a value of another type.
	Types []any
	// Items is the schema of the entries where Types adds an array.
	Items map[string]any
	// Reason says why, with the evidence.
	Reason string
}

// The compose-go types below are all of those Arcane v3.6.0 serves that
// marshal themselves to another JSON type than Huma, which reads the Go
// type, declares. Walking the Go type of every JSON response of Arcane
// v3.5.1 for a MarshalJSON, MarshalJSONTo or MarshalText (2026-12-30) found
// the rest to fit, and v3.6.0 has the same compose-go and the same such
// methods of its own: jsontext.Value (declared as any value), time.Time, netip.Addr,
// netip.Prefix and moby's HardwareAddr (strings, declared so), and Arcane's
// SwarmServiceSpec (the same object with other empty members left out).

// composeUnitBytes is why the compose-go byte sizes are widened: Arcane
// serves compose services as compose-go's types (v2.16.1 in Arcane v2.16.1
// and v2.17.0, v2.16.2 in Arcane v2.17.1 to v3.1.0, v2.17.0 in v3.1.1 to
// v3.3.1, v2.18.0 in v3.4.0 to v3.6.0, unchanged on this point), whose
// UnitBytes (an int64, so Huma declares "integer") marshals itself as a JSON
// string (compose-go types/bytes.go, UnitBytes.MarshalJSON writes "%d" in
// quotes). Arcane even reads strings back (types/project.go,
// composeUnmarshalers). The live e2e record (E2E_VALIDATE_OUTPUT,
// 2026-10-20) saw "0" for mem_limit, mem_reservation, mem_swappiness,
// memswap_limit and shm_size in project.compose, project.runtime,
// project.update and project.updates, and Arcane v3.5.1 sent "1048576" for
// the Rate of a blkio_config; the other UnitBytes fields (build shm_size,
// deploy resources memory, tmpfs size) are the same Go type, not yet seen
// live.
const composeUnitBytes = "compose-go UnitBytes marshals as a JSON string; Arcane's document says integer"

// composeDuration is why the compose-go durations are widened: Duration is
// an int64 too, and marshals itself as a string such as "30s" (compose-go
// types/duration.go, Duration.MarshalJSON, the same in v2.16.2, v2.17.0 and
// v2.18.0). Arcane v3.5.1 sent one live for a healthcheck's interval in
// project.runtime and project.update; the others are the same Go type.
const composeDuration = "compose-go Duration marshals as a JSON string; Arcane's document says integer"

// The four reasons below are of compose-go v2.18.0, each sent live by Arcane
// v3.5.1 in project.compose, project.runtime and project.update. The methods
// are the same since v2.16.1, but for SSHKey's, whose text of a key with a
// path was no JSON at all until v2.17.0.
const (
	// composeFileMode: FileMode is an int64 (types/types.go,
	// FileMode.MarshalJSON writes "0%o" in quotes), "0440" for one.
	composeFileMode = "compose-go FileMode marshals as a JSON string in octal; Arcane's document says integer"
	// composeHostsList: HostsList is a map of name to addresses
	// (types/hostList.go, HostsList.MarshalJSON writes a sorted list of
	// "name=address").
	composeHostsList = "compose-go HostsList marshals as an array of strings; Arcane's document says object"
	// composeSSHKey: SSHKey is a struct of id and path (types/ssh.go,
	// SSHKey.MarshalJSON writes "id=path", or "default" alone).
	composeSSHKey = "compose-go SSHKey marshals as a JSON string; Arcane's document says object"
	// composeUlimits: UlimitsConfig is a struct of single, soft and hard
	// (types/types.go, UlimitsConfig.MarshalJSON writes single as a bare
	// integer when it is set, and otherwise the object, with soft and hard
	// in lower case; the Soft and Hard are of its MarshalYAML).
	composeUlimits = "compose-go UlimitsConfig marshals as an integer when it has one limit; Arcane's document says object"
)

// outputOverrides is the table, one row per component property, or per
// component. Arcane v3's document names the compose-go service config
// ServiceConfig and its pre_start hook containers PreStartHook (v2 had three
// names), so each gets its rows.
var outputOverrides = func() []outputOverride {
	var rows []outputOverride
	stringOrInteger := []any{"integer", "string"}
	for _, c := range []string{"ServiceConfig", "PreStartHook", "BuildConfig"} {
		rows = append(rows, outputOverride{
			Component: c, Property: "extra_hosts", Types: []any{"object", "array"},
			Items: map[string]any{"type": "string"}, Reason: composeHostsList,
		})
	}
	for _, c := range []string{"ServiceConfigObjConfig", "ServiceSecretConfig"} {
		rows = append(rows, outputOverride{Component: c, Property: "mode", Types: stringOrInteger, Reason: composeFileMode})
	}
	for _, c := range []string{"ServiceConfig", "PreStartHook"} {
		for _, p := range []string{"mem_limit", "mem_reservation", "mem_swappiness", "memswap_limit", "shm_size"} {
			rows = append(rows, outputOverride{Component: c, Property: p, Types: stringOrInteger, Reason: composeUnitBytes})
		}
		rows = append(rows, outputOverride{Component: c, Property: "stop_grace_period", Types: stringOrInteger, Reason: composeDuration})
	}
	for _, p := range []string{"interval", "timeout", "start_period", "start_interval"} {
		rows = append(rows, outputOverride{Component: "HealthCheckConfig", Property: p, Types: stringOrInteger, Reason: composeDuration})
	}
	return append(rows,
		outputOverride{Component: "UpdateConfig", Property: "delay", Types: stringOrInteger, Reason: composeDuration},
		outputOverride{Component: "UpdateConfig", Property: "monitor", Types: stringOrInteger, Reason: composeDuration},
		outputOverride{Component: "RestartPolicy", Property: "delay", Types: stringOrInteger, Reason: composeDuration},
		outputOverride{Component: "RestartPolicy", Property: "window", Types: stringOrInteger, Reason: composeDuration},
		outputOverride{Component: "BuildConfig", Property: "shm_size", Types: stringOrInteger, Reason: composeUnitBytes},
		outputOverride{Component: "Resource", Property: "memory", Types: stringOrInteger, Reason: composeUnitBytes},
		outputOverride{Component: "ServiceVolumeTmpfs", Property: "size", Types: stringOrInteger, Reason: composeUnitBytes},
		outputOverride{Component: "ThrottleDevice", Property: "Rate", Types: stringOrInteger, Reason: composeUnitBytes},
		outputOverride{Component: "SSHKey", Types: []any{"object", "string"}, Reason: composeSSHKey},
		outputOverride{Component: "UlimitsConfig", Types: []any{"object", "integer"}, Reason: composeUlimits},
	)
}()

// target is the schema in components that the override widens: a component's
// property, or with no Property the component. Nil when a document has no
// such schema there.
func (o outputOverride) target(components map[string]any) map[string]any {
	comp := asMap(components[o.Component])
	if o.Property == "" {
		return comp
	}
	return asMap(asMap(comp["properties"])[o.Property])
}

// outputComponents returns the components output schemas are derived from:
// the document's, with the overridden types replaced in copies of their
// components. Built once per Spec.
func (s *Spec) outputComponents() map[string]any {
	if s.outComponents != nil {
		return s.outComponents
	}
	out := maps.Clone(s.components)
	if out == nil {
		out = map[string]any{}
	}
	copied := map[string]bool{}
	for _, o := range outputOverrides {
		if o.target(out) == nil {
			continue
		}
		if !copied[o.Component] {
			copied[o.Component] = true
			out[o.Component] = deepCopy(out[o.Component])
		}
		schema := o.target(out)
		schema["type"] = o.Types
		if o.Items != nil {
			schema["items"] = o.Items
		}
	}
	s.outComponents = out
	return out
}
