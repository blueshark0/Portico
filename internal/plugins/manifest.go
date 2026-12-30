package plugins

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
)

type ServerChoice struct {
	Name     string         `json:"name"`
	Selected string         `json:"selected"`
	Options  []ServerOption `json:"options"`
}

type ServerOption struct {
	Client          string `json:"client"`
	Endpoint        string `json:"endpoint"`
	NeedsPluginData bool   `json:"needsPluginData"`
}

func (pub *publication) manifestServers(groups map[string][]json.RawMessage) error {
	for _, raw := range groups[""] {
		if err := pub.servers(raw); err != nil {
			return err
		}
	}
	owners := map[string]string{}
	for _, client := range clients {
		part := publication{Items: map[string]payload{}, Titles: map[string]string{}}
		for _, raw := range groups[client] {
			if err := part.servers(raw); err != nil {
				return err
			}
		}
		for k, v := range part.Items {
			prev, found := pub.Items[k]
			if !found {
				owners[k] = client
				pub.Items[k], pub.Titles[k] = v, part.Titles[k]
				continue
			}
			if prev.Baseline == v.Baseline {
				continue
			}
			if owners[k] == "" {
				return errors.New("duplicate_resource")
			}
			if pub.Variants == nil {
				pub.Variants = map[string]map[string]payload{}
			}
			pub.Variants[k] = map[string]payload{owners[k]: prev, client: v}
		}
	}
	return nil
}

func (pub publication) serverChoices(st *library, old map[string]Resource) []ServerChoice {
	var choices []ServerChoice
	for _, k := range slices.Sorted(maps.Keys(pub.Variants)) {
		variants := pub.Variants[k]
		choice := ServerChoice{Name: pub.Titles[k], Selected: st.Data[old[k].ID].ManifestClient}
		for _, client := range clients {
			v, ok := variants[client]
			if !ok {
				continue
			}
			option := ServerOption{Client: client, Endpoint: endpointHint(v)}
			for _, arg := range v.Server.Args {
				if strings.Contains(arg, "${CLAUDE_PLUGIN_DATA}") || strings.Contains(arg, "${PLUGIN_DATA}") {
					option.NeedsPluginData = true
				}
			}
			choice.Options = append(choice.Options, option)
		}
		choices = append(choices, choice)
	}
	return choices
}

func (pub publication) selectServers(selected map[string]string) error {
	if len(selected) != len(pub.Variants) {
		return errors.New("invalid_server_choice")
	}
	for k, variants := range pub.Variants {
		client := selected[pub.Titles[k]]
		v, ok := variants[client]
		if !ok {
			return errors.New("invalid_server_choice")
		}
		v.ManifestClient = client
		pub.Items[k] = v
	}
	return nil
}
