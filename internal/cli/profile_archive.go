package cli

import (
	"archive/tar"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

// Official profile_cmd._profile_export / _profile_import over profiles.export_profile /
// import_profile, profiles_export_scrub.py and archive_safe.py.
func init() {
	Register("profile export", withStartupHome(cmdProfileExport))
	Register("profile import", withStartupHome(cmdProfileImport))
}

//go:embed data/profile_tables.json
var profileTablesJSON []byte

var profileTables struct {
	CredentialPaths            []string `json:"credential_paths"`
	StoreCopyRe                string   `json:"store_copy_re"`
	ExportCredentialFiles      []string `json:"export_credential_files"`
	DefaultExportIncludeRoot   []string `json:"default_export_include_root"`
	DefaultExportExcludeRoot   []string `json:"default_export_exclude_root"`
	PMRuntimeRootDirs          []string `json:"pm_runtime_root_dirs"`
	ProfileDirs                []string `json:"profile_dirs"`
	CloneConfigFiles           []string `json:"clone_config_files"`
	CloneSubdirFiles           []string `json:"clone_subdir_files"`
	CloneAllStrip              []string `json:"clone_all_strip"`
	CloneAllDefaultExcludeRoot []string `json:"clone_all_default_exclude_root"`
	CloneAllHistoryExcludeRoot []string `json:"clone_all_history_exclude_root"`
	PlaceholderEnv             string   `json:"placeholder_env"`
}

var storeCopyRe *regexp.Regexp

func init() {
	_ = json.Unmarshal(profileTablesJSON, &profileTables)
	storeCopyRe = regexp.MustCompile(`^(?:` + profileTables.StoreCopyRe + `)$`)
}

func foldParts(parts []string) []string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = strings.ToLower(p)
	}
	return out
}

func hasPartsPrefix(parts, prefix []string) bool {
	if len(prefix) > len(parts) {
		return false
	}
	for i := range prefix {
		if parts[i] != prefix[i] {
			return false
		}
	}
	return true
}

// profilePathIsPrivate is profiles.profile_path_is_private.
func profilePathIsPrivate(parts []string) bool {
	f := foldParts(parts)
	if len(f) == 1 && storeCopyRe.MatchString(f[0]) {
		return true
	}
	for _, s := range profileTables.CredentialPaths {
		if hasPartsPrefix(f, strings.Split(strings.ToLower(s), "/")) {
			return true
		}
	}
	return false
}

// nonExportable is profiles._non_exportable_entries for one entry.
func nonExportable(dir, entry string) bool {
	if entry == "__pycache__" {
		return true
	}
	for _, suf := range []string{".sock", ".tmp", ".pyc", ".pyo"} {
		if strings.HasSuffix(entry, suf) {
			return true
		}
	}
	st, err := os.Lstat(filepath.Join(dir, entry))
	if err != nil {
		return true
	}
	m := st.Mode()
	return !(m.IsRegular() || m.IsDir() || m&os.ModeSymlink != 0)
}

// exportCredentialEntry is profiles._export_credential_entries for one entry.
func exportCredentialEntry(dirParts []string, entry string) bool {
	for _, s := range profileTables.ExportCredentialFiles {
		store := strings.Split(s, "/")
		if entry != store[len(store)-1] {
			continue
		}
		head := store[:len(store)-1]
		if len(head) <= len(dirParts) && strings.Join(dirParts[len(dirParts)-len(head):], "/") == strings.Join(head, "/") {
			return true
		}
	}
	return false
}

func listdirSorted(dir string) []string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

// copytreeFiltered is shutil.copytree(symlinks=True, ignore=...) with copy2 metadata.
func copytreeFiltered(src, dst string, ignore func(dir string, entry string) bool) error {
	st, err := os.Stat(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, st.Mode().Perm()); err != nil {
		return err
	}
	for _, name := range listdirSorted(src) {
		if ignore != nil && ignore(src, name) {
			continue
		}
		s, d := filepath.Join(src, name), filepath.Join(dst, name)
		li, err := os.Lstat(s)
		if err != nil {
			return err
		}
		switch {
		case li.Mode()&os.ModeSymlink != 0:
			t, err := os.Readlink(s)
			if err != nil {
				return err
			}
			if err := os.Symlink(t, d); err != nil {
				return err
			}
		case li.IsDir():
			if err := copytreeFiltered(s, d, ignore); err != nil {
				return err
			}
		default:
			if err := copyFile2(s, d, li); err != nil {
				return err
			}
		}
	}
	os.Chmod(dst, st.Mode().Perm())
	os.Chtimes(dst, time.Now(), st.ModTime())
	return nil
}

func copyFile2(src, dst string, st os.FileInfo) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	out.Close()
	os.Chmod(dst, st.Mode().Perm())
	return os.Chtimes(dst, time.Now(), st.ModTime())
}

// shouldRedactExportFile is profiles_export_scrub._should_redact_export_file.
func shouldRedactExportFile(p string) bool {
	name := filepath.Base(p)
	low := strings.ToLower(name)
	if name == ".cursorrules" || strings.HasSuffix(low, ".env.example") || strings.HasPrefix(low, "config.yaml.") {
		return true
	}
	ext := strings.ToLower(pySuffix(name))
	switch ext {
	case ".md", ".txt", ".yaml", ".yml", ".json", ".jsonl", ".toml", ".ini", ".cfg", ".conf", ".py", ".sh",
		".bash", ".zsh", ".js", ".ts", ".tsx", ".jsx", ".css", ".html", ".xml", ".csv":
		return true
	}
	return false
}

// pySuffix is PurePath.suffix.
func pySuffix(name string) string {
	i := strings.LastIndex(name, ".")
	if i <= 0 || i == len(name)-1 {
		return ""
	}
	return name[i:]
}

func maskedEnvelopes(v any) (any, bool) {
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		changed := false
		for i, e := range x {
			var c bool
			out[i], c = maskedEnvelopes(e)
			changed = changed || c
		}
		return out, changed
	case *pyval.Map:
		if len(x.Keys) == 2 {
			_, hasEnc := x.Get("encoding")
			val, hasVal := x.Get("value")
			if s, ok := val.(string); hasEnc && hasVal && ok && s != "" {
				enc, _ := x.Get("encoding")
				m := pyval.NewMap()
				m.Set("encoding", enc)
				m.Set("value", "***")
				return m, s != "***"
			}
		}
		m := pyval.NewMap()
		changed := false
		for _, k := range x.Keys {
			e, _ := x.Get(k)
			ne, c := maskedEnvelopes(e)
			changed = changed || c
			m.Set(k, ne)
		}
		return m, changed
	}
	return v, false
}

// maskSecretEnvelopes is profiles_export_scrub._mask_secret_envelopes.
func maskSecretEnvelopes(text string) string {
	doc, err := pyval.FromJSON([]byte(text))
	if err != nil {
		return text
	}
	masked, changed := maskedEnvelopes(doc)
	if !changed {
		return text
	}
	return asciiEscape(pyJSONIndent2(masked))
}

// scrubExportSecrets is profiles_export_scrub.scrub_export_secrets.
func scrubExportSecrets(staged string) {
	filepath.WalkDir(staged, func(p string, d os.DirEntry, err error) error {
		if err != nil || p == staged {
			return nil
		}
		li, lerr := os.Lstat(p)
		if lerr != nil {
			return nil
		}
		isLink := li.Mode()&os.ModeSymlink != 0
		st, serr := os.Stat(p)
		if serr != nil || !st.Mode().IsRegular() || !shouldRedactExportFile(p) {
			return nil
		}
		raw, rerr := os.ReadFile(p)
		if rerr != nil || !utf8Valid(raw) {
			return nil
		}
		text := strings.TrimPrefix(string(raw), "\ufeff")
		red := redact.Force(maskSecretEnvelopes(text))
		if red == text {
			return nil
		}
		if isLink {
			os.Remove(p)
		}
		writeTextKeepMode(p, red)
		return nil
	})
}

func writeTextKeepMode(p, text string) error {
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o666)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	f.Close()
	return err
}

// profileExportDirectory is profiles._profile_export_directory.
func profileExportDirectory() (string, error) {
	insideGit := func(p string) bool {
		r := resolvePath(p)
		for {
			if _, err := os.Stat(filepath.Join(r, ".git")); err == nil {
				return true
			}
			parent := filepath.Dir(r)
			if parent == r {
				return false
			}
			r = parent
		}
	}
	d := filepath.Join(home.DefaultRoot(), "profile-exports")
	if !insideGit(d) {
		return d, nil
	}
	h, _ := os.UserHomeDir()
	for _, cand := range []string{filepath.Join(h, ".hermes-profile-exports"), filepath.Join(os.TempDir(), fmt.Sprintf("hermes-profile-exports-%d", os.Getuid()))} {
		if !insideGit(cand) {
			return cand, nil
		}
	}
	return "", errors.New("No safe automatic export destination: every candidate directory is inside a Git checkout. Provide an explicit output path outside the checkout (CLI: -o /path/outside/repo/profile.tar.gz).")
}

// profileExportPath is profiles.get_profile_export_path.
func profileExportPath(name string) (string, error) {
	canon, err := home.CanonValid(name)
	if err != nil {
		return "", err
	}
	d, err := profileExportDirectory()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(d, 0o777); err != nil {
		return "", err
	}
	if li, err := os.Lstat(d); err == nil && li.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("Export directory %s is a symlink; refusing to write a profile archive through it. Provide an explicit output path.", d)
	}
	var st syscall.Stat_t
	if syscall.Stat(d, &st) == nil && int(st.Uid) != os.Getuid() {
		return "", fmt.Errorf("Export directory %s is owned by another user; refusing to write a profile archive there. Provide an explicit output path.", d)
	}
	return filepath.Join(d, canon+"-"+time.Now().Format("20060102-150405")+".tar.gz"), nil
}

func cmdProfileExport(c *Ctx) int {
	name := strArg(c, "profile_name")
	output := strArg(c, "output")
	var err error
	if output == "" {
		output, err = profileExportPath(name)
	}
	var result string
	if err == nil {
		result, err = exportProfile(name, output)
	}
	if err != nil {
		fmt.Fprintf(c.Stdout, "Error: %s\n", err)
		return 1
	}
	fmt.Fprintf(c.Stdout, "✓ Exported '%s' to %s\n", name, result)
	return 0
}

// exportProfile is profiles.export_profile.
func exportProfile(name, output string) (string, error) {
	return exportProfileWithExtras(name, output, nil, false)
}

func exportProfileWithExtras(name, output string, files map[string]string, exclusive bool) (string, error) {
	canon, err := home.CanonValid(name)
	if err != nil {
		return "", err
	}
	dir := profileDir(canon)
	if !isDir(dir) {
		return "", unknownProfileError(canon)
	}
	base := strings.TrimSuffix(strings.TrimSuffix(filepath.Clean(output), ".tar.gz"), ".tgz")
	include := map[string]bool{}
	for _, n := range profileTables.DefaultExportIncludeRoot {
		include[n] = true
	}
	pm := map[string]bool{}
	for _, n := range profileTables.PMRuntimeRootDirs {
		pm[n] = true
	}
	ignore := func(d, entry string) bool {
		if nonExportable(d, entry) {
			return true
		}
		rel, _ := filepath.Rel(dir, d)
		var relParts []string
		if rel != "." {
			relParts = strings.Split(rel, string(filepath.Separator))
		}
		absParts := strings.Split(strings.TrimPrefix(d, "/"), "/")
		if exportCredentialEntry(absParts, entry) {
			return true
		}
		if canon == "default" {
			if entry == "package.json" || entry == "package-lock.json" {
				return true
			}
			return d == dir && !include[entry]
		}
		if profilePathIsPrivate(append(append([]string{}, relParts...), entry)) {
			return true
		}
		return d == dir && pm[entry]
	}
	tmp, err := os.MkdirTemp("", "tmp")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	staged := filepath.Join(tmp, canon)
	if err := copytreeFiltered(dir, staged, ignore); err != nil {
		return "", err
	}
	if len(files) > 0 {
		root, e := os.OpenRoot(staged)
		if e != nil {
			return "", e
		}
		defer root.Close()
		for rel, text := range files {
			parts, e := normalizeArchiveParts(rel)
			if e != nil {
				return "", e
			}
			dest := filepath.Join(parts...)
			if profilePathIsPrivate(parts) || exportCredentialEntry(parts[:len(parts)-1], parts[len(parts)-1]) {
				return "", fmt.Errorf("Unsafe archive member path: %s", rel)
			}
			if e = root.MkdirAll(filepath.Dir(dest), 0700); e != nil {
				return "", e
			}
			if st, err := root.Lstat(dest); err == nil && !st.Mode().IsRegular() {
				return "", fmt.Errorf("Unsafe archive member path: %s", rel)
			}
			if e = root.WriteFile(dest, []byte(text), 0600); e != nil {
				return "", e
			}
		}
	}
	scrubExportSecrets(staged)
	return makeTarGz(base, tmp, canon, dir, exclusive)
}

// makeTarGz is archive_safe.make_targz (GNU format, sorted recursion, absolute links into the
// source rewritten relative).
func makeTarGz(base, rootDir, baseDir, linkSource string, exclusive bool) (string, error) {
	archive := base + ".tar.gz"
	destDir := filepath.Dir(archive)
	source := ""
	if linkSource != "" {
		source = pyRealpath(linkSource)
	}
	f, err := os.CreateTemp(destDir, ".archive_*.tar.gz.tmp")
	if err != nil {
		return "", err
	}
	tmpPath := f.Name()
	fail := func(e error) (string, error) { f.Close(); os.Remove(tmpPath); return "", e }
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	var add func(p, arc string) error
	add = func(p, arc string) error {
		li, err := os.Lstat(p)
		if err != nil {
			return err
		}
		link := ""
		if li.Mode()&os.ModeSymlink != 0 {
			link, _ = os.Readlink(p)
			if source != "" && filepath.IsAbs(link) {
				real := pyRealpath(link)
				if real == source || strings.HasPrefix(real, source+"/") {
					relp, _ := filepath.Rel(source, real)
					inside := path.Join(baseDir, filepath.ToSlash(relp))
					if relp == "." {
						inside = baseDir
					}
					l, _ := filepath.Rel(path.Dir(arc), inside)
					link = filepath.ToSlash(l)
				}
			}
		}
		hdr, err := tar.FileInfoHeader(li, link)
		if err != nil {
			return err
		}
		hdr.Name = arc
		if li.IsDir() {
			hdr.Name = arc + "/"
		}
		hdr.Format = tar.FormatGNU
		var st syscall.Stat_t
		if syscall.Lstat(p, &st) == nil {
			hdr.Uid, hdr.Gid = int(st.Uid), int(st.Gid)
		}
		hdr.Uname, hdr.Gname = lookupUserGroup(hdr.Uid, hdr.Gid)
		hdr.ModTime = time.Unix(li.ModTime().Unix(), 0)
		hdr.AccessTime, hdr.ChangeTime = time.Time{}, time.Time{}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if li.Mode().IsRegular() {
			in, err := os.Open(p)
			if err != nil {
				return err
			}
			_, err = io.Copy(tw, in)
			in.Close()
			if err != nil {
				return err
			}
		}
		if li.IsDir() {
			for _, n := range listdirSorted(p) {
				if err := add(filepath.Join(p, n), arc+"/"+n); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := add(filepath.Join(rootDir, baseDir), baseDir); err != nil {
		return fail(err)
	}
	if err := tw.Close(); err != nil {
		return fail(err)
	}
	if err := gz.Close(); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	f.Close()
	if exclusive {
		defer os.Remove(tmpPath)
		if err := os.Link(tmpPath, archive); err != nil {
			return "", err
		}
		return archive, nil
	}
	if err := os.Rename(tmpPath, archive); err != nil {
		os.Remove(tmpPath)
		return "", err
	}
	return archive, nil
}

// normalizeArchiveParts is archive_safe.normalize_archive_parts.
func normalizeArchiveParts(member string) ([]string, error) {
	n := strings.ReplaceAll(member, "\\", "/")
	var parts []string
	for _, p := range strings.Split(n, "/") {
		if p != "" && p != "." {
			parts = append(parts, p)
		}
	}
	drive := len(member) >= 2 && member[1] == ':'
	if n == "" || strings.HasPrefix(n, "/") || drive || len(parts) == 0 || strIn("..", parts) {
		return nil, fmt.Errorf("Unsafe archive member path: %s", member)
	}
	return parts, nil
}

type tarMember struct {
	hdr  *tar.Header
	data []byte
}

func readTarGz(p string) ([]tarMember, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	var out []tarMember
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		var data []byte
		if isTarFile(h) {
			data, err = io.ReadAll(tr)
			if err != nil {
				return nil, err
			}
		}
		out = append(out, tarMember{h, data})
	}
}

func isTarDir(h *tar.Header) bool { return h.Typeflag == tar.TypeDir }

// isTarFile is TarInfo.isfile(): regular, old-style regular and contiguous members.
func isTarFile(h *tar.Header) bool {
	return h.Typeflag == tar.TypeReg || h.Typeflag == '\x00' || h.Typeflag == tar.TypeCont
}

func asciiEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 0x80 {
			b.WriteRune(r)
			continue
		}
		for _, u := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&b, "\\u%04x", u)
		}
	}
	return b.String()
}

// lookupUserGroup is tarfile's pwd/grp name lookup.
func lookupUserGroup(uid, gid int) (string, string) {
	un, gn := "", ""
	if u, err := user.LookupId(strconv.Itoa(uid)); err == nil {
		un = u.Username
	}
	if g, err := user.LookupGroupId(strconv.Itoa(gid)); err == nil {
		gn = g.Name
	}
	return un, gn
}

// archiveRootDirs is archive_safe.archive_root_dirs.
func archiveRootDirs(ms []tarMember) (map[string]bool, error) {
	out := map[string]bool{}
	for _, m := range ms {
		parts, err := normalizeArchiveParts(m.hdr.Name)
		if err != nil {
			return nil, err
		}
		if len(parts) > 1 || isTarDir(m.hdr) {
			out[parts[0]] = true
		}
	}
	return out, nil
}

// safeExtractTarGz is archive_safe.safe_extract_targz(allow_symlinks=True).
func safeExtractTarGz(ms []tarMember, dest string) error {
	type link struct {
		m            tarMember
		target, root string
	}
	var links []link
	for _, m := range ms {
		parts, err := normalizeArchiveParts(m.hdr.Name)
		if err != nil {
			return err
		}
		target := filepath.Join(append([]string{dest}, parts...)...)
		switch m.hdr.Typeflag {
		case tar.TypeDir:
			os.MkdirAll(target, 0o777)
			continue
		case tar.TypeSymlink:
			links = append(links, link{m, target, filepath.Join(dest, parts[0])})
			continue
		default:
			if isTarFile(m.hdr) {
				break
			}
			return fmt.Errorf("Unsupported archive member type: %s", m.hdr.Name)
		}
		os.MkdirAll(filepath.Dir(target), 0o777)
		if err := os.WriteFile(target, m.data, 0o666); err != nil {
			return err
		}
		os.Chmod(target, os.FileMode(m.hdr.Mode&0o777))
	}
	made := map[string]bool{}
	for _, l := range links {
		ln := strings.ReplaceAll(l.m.hdr.Linkname, "\\", "/")
		rel, _ := filepath.Rel(l.root, l.target)
		escapes := strings.HasPrefix(ln, "/") || (len(l.m.hdr.Linkname) >= 2 && l.m.hdr.Linkname[1] == ':')
		for p := filepath.Dir(rel); p != "." && p != "/" && !escapes; p = filepath.Dir(p) {
			if li, err := os.Lstat(filepath.Join(l.root, p)); err == nil && li.Mode()&os.ModeSymlink != 0 {
				escapes = true
			}
		}
		if escapes {
			return fmt.Errorf("Archive symlink escapes the destination: %s", l.m.hdr.Name)
		}
		os.MkdirAll(filepath.Dir(l.target), 0o777)
		if lexists(l.target) {
			return fmt.Errorf("Archive symlink collides with another member: %s", l.m.hdr.Name)
		}
		if err := os.Symlink(ln, l.target); err != nil {
			return fmt.Errorf("Cannot create the archive symlink %s on this system: %s", l.m.hdr.Name, err)
		}
		made[l.target] = true
	}
	roots := map[string]bool{}
	for _, l := range links {
		roots[l.root] = true
	}
	for root := range roots {
		moved := filepath.Join(filepath.Dir(root), fmt.Sprintf(".%x", time.Now().UnixNano()))
		if err := os.Rename(root, moved); err != nil {
			return err
		}
		var bad error
		for _, l := range links {
			if l.root != root {
				continue
			}
			rel, _ := filepath.Rel(root, l.target)
			realRoot := pyRealpath(moved)
			r := pyRealpath(filepath.Join(moved, rel))
			if r != realRoot && !strings.HasPrefix(r, realRoot+"/") {
				bad = fmt.Errorf("Archive symlink escapes the destination: %s", l.m.hdr.Name)
				break
			}
		}
		os.Rename(moved, root)
		if bad != nil {
			return bad
		}
	}
	return nil
}

func cmdProfileImport(c *Ctx) int {
	dir, err := importProfile(strArg(c, "archive"), strArg(c, "import_name"))
	if err != nil {
		fmt.Fprintf(c.Stdout, "Error: %s\n", err)
		return 1
	}
	name := filepath.Base(dir)
	fmt.Fprintf(c.Stdout, "✓ Imported profile '%s' at %s\n", name, dir)
	if checkAliasCollision(name) == "" {
		if wp, ok := createWrapperScript(c.Stdout, name, name); ok {
			fmt.Fprintf(c.Stdout, "  Wrapper created: %s\n", wp)
		}
	}
	fmt.Fprintln(c.Stdout)
	return 0
}

// importProfile is profiles.import_profile.
func importProfile(archivePath, name string) (string, error) {
	if _, err := os.Stat(archivePath); err != nil {
		return "", fmt.Errorf("Archive not found: %s", archivePath)
	}
	ms, err := readTarGz(archivePath)
	if err != nil {
		return "", err
	}
	roots, err := archiveRootDirs(ms)
	if err != nil {
		return "", err
	}
	root := ""
	if len(roots) == 1 {
		for r := range roots {
			root = r
		}
	}
	inferred := name
	if inferred == "" {
		inferred = root
	}
	if inferred == "" {
		return "", errors.New("Cannot determine profile name from archive. Specify it explicitly: hermes profile import <archive> --name <name>")
	}
	if root == "" {
		return "", errors.New("Profile archive must contain exactly one top-level directory.")
	}
	canon, err := home.CanonValid(inferred)
	if err != nil {
		return "", err
	}
	if canon == "default" {
		return "", errors.New("Cannot import as 'default' — that is the built-in root profile (~/.hermes). Specify a different name: hermes profile import <archive> --name <name>")
	}
	dir := profileDir(canon)
	if lexists(dir) {
		return "", profileExistsError(canon, dir)
	}
	os.MkdirAll(filepath.Dir(dir), 0o777)
	staging, err := os.MkdirTemp(filepath.Dir(dir), "."+canon+".staging-")
	if err != nil {
		return "", err
	}
	defer rmtreeWithRetry(staging)
	if err := safeExtractTarGz(ms, staging); err != nil {
		return "", err
	}
	extracted := filepath.Join(staging, root)
	if !isDir(extracted) {
		return "", fmt.Errorf("Profile archive root is missing or invalid: %s", root)
	}
	if err := prepareImportedTree(extracted); err != nil {
		return "", err
	}
	if err := os.Rename(extracted, dir); err != nil {
		if lexists(dir) {
			return "", profileExistsError(canon, dir)
		}
		return "", err
	}
	os.Remove(profileTombstone(dir))
	return dir, nil
}

// prepareImportedTree is profiles_initialization.prepare_imported_tree.
func prepareImportedTree(staged string) error {
	for _, name := range listdirSorted(staged) {
		if strIn(name, profileTables.PMRuntimeRootDirs) {
			p := filepath.Join(staged, name)
			if err := os.RemoveAll(p); err != nil {
				return err
			}
		}
	}
	dropOtherAccess(filepath.Join(staged, "config.yaml"))
	env := filepath.Join(staged, ".env")
	if li, err := os.Lstat(env); err == nil && li.Mode()&os.ModeSymlink != 0 {
		f, err := os.CreateTemp(staged, ".env.")
		if err != nil {
			return err
		}
		if src, err := os.Open(env); err == nil {
			io.Copy(f, src)
			src.Close()
		}
		f.Close()
		if err := os.Rename(f.Name(), env); err != nil {
			return err
		}
	}
	if st, err := os.Stat(env); err == nil && st.Mode().IsRegular() {
		os.Chmod(env, 0o600)
	}
	return nil
}

// dropOtherAccess is config_backend.drop_other_access.
func dropOtherAccess(p string) {
	if home.Managed(home.Dir()) || home.ChmodSkipped() {
		return
	}
	st, err := os.Stat(p)
	if err != nil {
		return
	}
	if m := st.Mode().Perm(); m&0o007 != 0 {
		os.Chmod(p, m&^0o007)
	}
}

// pyRealpath is os.path.realpath (non-strict): symlinks are followed component by component and
// a missing tail is kept as written.
func pyRealpath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return realpathWalk("/", strings.Split(strings.TrimPrefix(abs, "/"), "/"), map[string]bool{})
}

func realpathWalk(base string, rest []string, seen map[string]bool) string {
	cur := base
	for i, part := range rest {
		switch part {
		case "", ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, part)
		li, err := os.Lstat(next)
		if err != nil || li.Mode()&os.ModeSymlink == 0 {
			cur = next
			continue
		}
		if seen[next] {
			return filepath.Join(append([]string{next}, rest[i+1:]...)...)
		}
		seen[next] = true
		target, _ := os.Readlink(next)
		start := cur
		if filepath.IsAbs(target) {
			start = "/"
		}
		cur = realpathWalk(start, strings.Split(strings.TrimPrefix(target, "/"), "/"), seen)
		delete(seen, next)
	}
	return cur
}
