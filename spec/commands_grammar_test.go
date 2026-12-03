package spec

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProvidesCommandsGrammar(t *testing.T) {
	for _, kind := range []string{KindWorkload, KindMixin, KindSet} {
		for _, value := range []string{"true", "false", "null"} {
			t.Run(kind+"/"+value, func(t *testing.T) {
				raw := []byte("schemaVersion: \"3\"\nkind: " + kind + "\nversion: 1.0.0\nprovidesCommands: " + value + "\n")
				d, err := Decode(raw)
				require.NoError(t, err)
				_, err = ValidateRaw(raw, d)
				if kind == KindWorkload && value != "null" {
					require.NoError(t, err)
				} else {
					require.ErrorContains(t, err, "providesCommands")
				}
			})
		}
	}
}

func TestPublishedRefusesCommandDiscoveryInstruction(t *testing.T) {
	for _, field := range []string{
		"providesCommands: true\n",
		"providesCommands: false\n",
		"providesCommands:\n",
		"<<: {providesCommands: true}\n",
		"<<: {<<: {providesCommands: false}}\n",
		"<<: {providesCommands: null}\n",
	} {
		t.Run(strings.TrimSpace(field), func(t *testing.T) {
			raw := []byte("schemaVersion: \"3\"\nkind: workload\nversion: 1.0.0\n" + field)
			d, err := Decode(raw)
			require.NoError(t, err)
			_, err = ValidatePublished(raw, d)
			require.ErrorContains(t, err, "published descriptor still carries providesCommands")
			out, err := WithoutProvidesCommands(raw)
			require.NoError(t, err)
			published, err := Decode(out)
			require.NoError(t, err)
			_, err = ValidatePublished(out, published)
			require.NoError(t, err)
		})
	}
}

func TestCommandInstructionRemovalPreservesCommentsAndAliases(t *testing.T) {
	raw := []byte("# Keep the author's introduction.\nschemaVersion: \"3\"\nkind: workload\nversion: 1.0.0\n" +
		"# Command discovery is authored only.\nprovidesCommands: true\n" +
		"providesFrom: {python: &path /usr/bin/python3}\n" +
		"description: *path # Keep the surviving alias value.\n")
	out, err := WithoutProvidesCommands(raw)
	require.NoError(t, err)
	out, err = WithoutProvidesFrom(out)
	require.NoError(t, err)
	d, err := Decode(out)
	require.NoError(t, err)
	require.Equal(t, "/usr/bin/python3", d.Description)
	require.NotContains(t, string(out), "providesCommands:")
	require.NotContains(t, string(out), "providesFrom:")
	require.Contains(t, string(out), "Keep the author's introduction")
	require.Contains(t, string(out), "Keep the surviving alias value")
	require.Contains(t, string(out), "Command discovery is authored only")
	_, err = ValidatePublished(out, d)
	require.NoError(t, err)

	plain := []byte("schemaVersion: \"3\"\nkind: workload\nversion: 1.0.0\n")
	out, err = WithoutProvidesCommands(plain)
	require.NoError(t, err)
	require.Equal(t, plain, out)
}

func TestProvidesCommandsSchemaMatchesGrammar(t *testing.T) {
	schema := loadSchema(t)
	require.Equal(t, "boolean", at(t, schema, "properties", providesCommandsField)["type"])
	var rule map[string]any
	for _, item := range schema["allOf"].([]any) {
		candidate := item.(map[string]any)
		condition, _ := candidate["if"].(map[string]any)
		if required, _ := condition["required"].([]any); len(required) == 1 && required[0] == providesCommandsField {
			rule = candidate
		}
	}
	require.NotNil(t, rule)
	require.Equal(t, KindWorkload, at(t, rule, "then", "properties", "kind")["const"])
	require.Equal(t, []any{"kits"}, at(t, rule, "then", "not")["required"])
}

func TestCommandInstructionRemovalKeepsCommentsOnEmptyMerges(t *testing.T) {
	for _, merged := range []string{
		"<<:\n  # Keep the discovery rationale.\n  providesCommands: true\n",
		"<<: # Keep the merge rationale.\n  providesCommands: true # Keep the switch rationale.\n",
		"<<: [{providesCommands: true}] # Keep the sequence rationale.\n",
	} {
		raw := []byte("schemaVersion: \"3\"\nkind: workload\nversion: 1.0.0\n" + merged)
		out, err := WithoutProvidesCommands(raw)
		require.NoError(t, err)
		for _, line := range strings.Split(merged, "\n") {
			if _, comment, found := strings.Cut(line, "#"); found {
				require.Contains(t, string(out), "#"+comment)
			}
		}
		d, err := Decode(out)
		require.NoError(t, err)
		require.Nil(t, d.ProvidesCommands)
		_, err = ValidatePublished(out, d)
		require.NoError(t, err)
	}
}
