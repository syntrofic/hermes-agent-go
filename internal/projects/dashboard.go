package projects

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
)

// MergeKey normalizes a path exactly as the per-profile project tree does.
func MergeKey(path string) string { return pathKey(path) }

// DashboardList never creates projects.db or reconciles discovery policy.
// A profile with no declared projects can still contribute automatic groups.
func DashboardList(dir string) ([]Project, error) {
	return DashboardProjects(dir,false)
}

func DashboardProjects(dir string,includeArchived bool) ([]Project, error) {
	path, e := filepath.Abs(filepath.Join(dir, "projects.db"))
	if e != nil {
		return nil, e
	}
	if st, e := os.Lstat(path); os.IsNotExist(e) {
		return nil, nil
	} else if e != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("unavailable projects database")
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)"}
	db, e := sql.Open("sqlite", uri.String())
	if e != nil {
		return nil, e
	}
	defer db.Close()
	return (&Store{DB: db}).List(includeArchived)
}
