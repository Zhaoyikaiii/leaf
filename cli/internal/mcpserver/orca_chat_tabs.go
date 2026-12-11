package mcpserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Orca 1.4's agent list/show can retain a chat after its tab is closed. Its
// local mail router uses the tab index, including chats explicitly kept in
// the background. Read only these routing keys, in one SQLite snapshot.
func openOrcaChatIDs(ctx context.Context) (map[string]bool, error) {
	if env := os.Getenv("ORCA_ENVIRONMENT"); env != "local" && (env != "" ||
		os.Getenv("ORCA_PAIRING_CODE") != "" || os.Getenv("ORCA_REMOTE_PAIRING") != "") {
		return nil, errors.New("chat visibility requires the local Orca profile; run Leaf on the recipient's host")
	}
	dir := os.Getenv("ORCA_USER_DATA_PATH")
	if dir == "" {
		if os.Getenv("ORCA_DEV_REPO_ROOT") != "" {
			return nil, errors.New("set ORCA_USER_DATA_PATH to the active Orca development profile")
		}
		root, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(root, "orca")
	}
	path, err := filepath.Abs(filepath.Join(dir, "agent-session-domain.db"))
	if err != nil {
		return nil, err
	}
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path // Windows drive-letter file URI
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(2000)"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	// A sentinel distinguishes a known empty index from an uninitialized one.
	rows, err := db.QueryContext(ctx, `WITH recorded AS
		(SELECT 1 FROM agent_session_store_meta WHERE key = 'session_tabs_recorded')
		SELECT '' FROM recorded
		UNION ALL SELECT session_id FROM agent_session_tabs, recorded
		UNION ALL SELECT ids.value FROM agent_session_store_meta AS m,
			json_each(m.value) AS ids, recorded WHERE m.key = 'background_sessions' AND ids.type = 'text'`)
	if err != nil {
		return nil, fmt.Errorf("read Orca's local chat-tab index: %w", err)
	}
	defer rows.Close()
	ids := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !ids[""] {
		return nil, errors.New("Orca has not recorded its local chat-tab index")
	}
	delete(ids, "")
	return ids, nil
}
