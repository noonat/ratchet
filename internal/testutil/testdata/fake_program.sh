#!/bin/sh
echo "args=$*"
for name in HOME XDG_CONFIG_HOME XDG_STATE_HOME XDG_DATA_HOME CLAUDE_CONFIG_DIR; do
	eval "echo \"$name=\${$name-unset}\""
done
echo "found=$(command -v claude) $(command -v podman)"
