---
description: Open the Dash0 session details page for the current session.
---

# Open Session

Prints the Dash0 session URL and opens it in the browser.

## Steps

1. Get the session URL by running:

```bash
echo '{"session_id": "${CLAUDE_SESSION_ID}"}' | CLAUDE_PLUGIN_OPTION_OTLP_URL="${user_config.OTLP_URL}" "${CLAUDE_PLUGIN_ROOT}/claude/claude-on-event.sh" session-url
```

If the value after `CLAUDE_PLUGIN_OPTION_OTLP_URL=` in the command above starts with `$`, the OTLP URL is not set in the plugin settings. Leave out the `CLAUDE_PLUGIN_OPTION_OTLP_URL="..."` part, so the URL comes from the config file or `DASH0_OTLP_URL` instead.

2. Print the URL to the user.

3. Open it in the default browser:
   - macOS: `open <url>`
   - Linux: `xdg-open <url>`
