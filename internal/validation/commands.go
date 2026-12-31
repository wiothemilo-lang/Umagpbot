// Package validation contains offline checks independent of the import implementation.
package validation

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/bwmarrin/discordgo"
)

//go:embed legacy_commands.json
var legacyContract []byte

type commandOption struct {
	Name     string                                 `json:"name"`
	Type     discordgo.ApplicationCommandOptionType `json:"type"`
	Required bool                                   `json:"required"`
}

type commandContract struct {
	Options []commandOption  `json:"options"`
	Admin   bool             `json:"admin"`
	Choices map[string][]any `json:"choices"`
}

type Contract struct {
	SchemaVersion int                        `json:"schema_version"`
	SourceCommit  string                     `json:"source_commit"`
	SourcePath    string                     `json:"source_path"`
	SourceSHA256  string                     `json:"source_sha256"`
	Commands      map[string]commandContract `json:"commands"`
}

type Definition struct {
	Command *discordgo.ApplicationCommand
	Admin   bool
	Feature int
}

type CompatibilityResult struct {
	OriginalCommands int      `json:"original_commands_matched"`
	NewCommands      int      `json:"new_commands"`
	Checks           []string `json:"checks"`
}

func LegacyContract() (Contract, error) {
	var c Contract
	if err := json.Unmarshal(legacyContract, &c); err != nil {
		return c, err
	}
	if c.SchemaVersion != 1 || len(c.Commands) != 40 {
		return c, errors.New("invalid legacy command contract")
	}
	return c, nil
}

// VerifyLegacySource checks the exact Git blob bytes, including line endings.
func VerifyLegacySource(source []byte) error {
	c, err := LegacyContract()
	if err != nil {
		return err
	}
	digest := sha256.Sum256(source)
	if hex.EncodeToString(digest[:]) != c.SourceSHA256 {
		return errors.New("legacy source SHA-256 differs from the command contract")
	}
	return nil
}

func CheckCommands(raw []byte) (CompatibilityResult, error) {
	result := CompatibilityResult{}
	c, err := LegacyContract()
	if err != nil {
		return result, err
	}
	var registry []Definition
	if err = json.Unmarshal(raw, &registry); err != nil {
		return result, errors.New("invalid command registry JSON")
	}
	const extra = 48
	if len(registry) != len(c.Commands)+extra {
		return result, fmt.Errorf("expected %d commands, got %d", len(c.Commands)+extra, len(registry))
	}
	current := make(map[string]Definition, len(registry))
	features := map[int]bool{}
	for _, d := range registry {
		if d.Command == nil || d.Command.Name == "" {
			return result, errors.New("empty command definition")
		}
		if _, exists := current[d.Command.Name]; exists {
			return result, fmt.Errorf("duplicate command: %s", d.Command.Name)
		}
		current[d.Command.Name] = d
		if d.Feature != 0 {
			if d.Feature < 1 || d.Feature > extra || features[d.Feature] {
				return result, fmt.Errorf("feature IDs must be unique in 1..%d", extra)
			}
			features[d.Feature] = true
		}
		if d.Admin && (d.Command.DefaultMemberPermissions == nil || *d.Command.DefaultMemberPermissions != discordgo.PermissionAdministrator || d.Command.DMPermission == nil || *d.Command.DMPermission) {
			return result, fmt.Errorf("administrator permission differs: %s", d.Command.Name)
		}
	}
	if len(features) != extra {
		return result, fmt.Errorf("expected %d new feature IDs", extra)
	}
	for name, expected := range c.Commands {
		d, exists := current[name]
		if !exists {
			return result, fmt.Errorf("missing legacy command: %s", name)
		}
		if d.Feature != 0 || d.Admin != expected.Admin || len(d.Command.Options) != len(expected.Options) {
			return result, fmt.Errorf("command contract differs: %s", name)
		}
		for i, want := range expected.Options {
			o := d.Command.Options[i]
			if o == nil || (commandOption{o.Name, o.Type, o.Required}) != want {
				return result, fmt.Errorf("option contract differs: %s option %d", name, i+1)
			}
			if values, ok := expected.Choices[o.Name]; ok {
				got := make([]any, 0, len(o.Choices))
				for _, choice := range o.Choices {
					if choice == nil {
						return result, fmt.Errorf("empty choice: %s", name)
					}
					got = append(got, choice.Value)
				}
				if !reflect.DeepEqual(got, values) {
					return result, fmt.Errorf("literal choices differ: %s/%s", name, o.Name)
				}
			}
		}
	}
	return CompatibilityResult{len(c.Commands), len(features), []string{"names", "option_order", "option_types", "required_options", "literal_choices", "admin_permissions", "unique_feature_ids"}}, nil
}
