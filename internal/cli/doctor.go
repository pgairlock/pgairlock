package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/spf13/cobra"

	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/lab/golden"
)

// Check statuses.
const (
	checkPass = "pass"
	checkFail = "fail"
	checkWarn = "warn"
	checkSkip = "skip"
)

type doctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

type doctorData struct {
	Checks []doctorCheck `json:"checks"`
	Failed int           `json:"failed"`
}

// labRole is what doctor reads about a lab role from pg_roles.
type labRole struct {
	Login, Superuser, CreateDB, CreateRole, Replication, BypassRLS, Inherit bool
	MemberOf                                                                []string
}

type labTemplate struct {
	IsTemplate, AllowConn bool
	Size                  int64
}

// labInspector is the read-only view doctor needs of the lab server.
type labInspector interface {
	ServerVersionNum(ctx context.Context) (int, error)
	Role(ctx context.Context, name string) (labRole, bool, error)
	Template(ctx context.Context, name string) (labTemplate, bool, error)
	Login(ctx context.Context, user, password string) error // to the maintenance database
	Close()
}

type doctorInputs struct {
	dsn, cfgPath, template string
	port                   int
	dsnFlag, portFlag      bool // given as flags: lab init must be told, it reads only $PGAIRLOCK_LAB_DSN/_PORT
	connect                func(ctx context.Context, dsn string, port int) (labInspector, error)
}

// doctorConnect opens the admin connection (a variable for tests).
var doctorConnect = func(ctx context.Context, dsn string, port int) (labInspector, error) {
	c, err := golden.ConnectLab(ctx, dsn, port)
	if err != nil {
		return nil, err
	}
	return pgxLab{c}, nil
}

// labContainer is the lab container the README and the quickstart start; the fixes below name it.
const labContainer = "pgairlock-lab"

// labUpFix starts the documented lab container, or creates it publishing the inspected lab port.
func labUpFix(in doctorInputs) string {
	port := uint16(golden.DefaultLabPort)
	if p, err := golden.LabPort(in.port); err == nil {
		port = p
	}
	return fmt.Sprintf("start the lab: docker start %s, or create it: docker run -d --name %s -p 127.0.0.1:%d:5432 -e POSTGRES_PASSWORD=lab postgres:17 -c log_lock_waits=on -c deadlock_timeout=10ms",
		labContainer, labContainer, port)
}

// labInitFix is the lab init command for the inspected lab and template; force when it exists but is not valid.
// An endpoint given as a flag is carried over (lab init takes --dsn and reads the port from the environment),
// with the password replaced by a placeholder.
func labInitFix(in doctorInputs, force bool) string {
	cmd := "pgairlock lab init"
	if in.portFlag {
		cmd = fmt.Sprintf("%s=%d %s", golden.LabPortEnv, in.port, cmd)
	}
	if in.dsnFlag {
		cmd += " --dsn '" + redactedLabDSN(in.dsn) + "'"
	}
	if force {
		cmd += " --force"
	}
	if in.template != defaultTemplate {
		cmd += " --template " + shellQuote(in.template)
	}
	if in.cfgPath != golden.DefaultLabConfigPath() {
		cmd += " --lab-config " + shellQuote(in.cfgPath)
	}
	return cmd
}

// shellQuote returns s as one POSIX shell word: unchanged when it has only safe characters, else single-quoted.
func shellQuote(s string) string {
	safe := s != ""
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_./:@%+=,-", r)) {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// redactedLabDSN rebuilds the DSN from its parsed parts with a <password> placeholder, so the password is
// never echoed whatever its encoding or the DSN form (URL or keyword/value). Only the parts lab init needs
// are kept: user, host, port, database and sslmode=disable (the lab is loopback only).
func redactedLabDSN(dsn string) string {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return "postgres://postgres:<password>@127.0.0.1:<lab port>/postgres?sslmode=disable"
	}
	u := url.URL{Scheme: "postgres", User: url.User(cfg.User), Host: net.JoinHostPort(cfg.Host, strconv.Itoa(int(cfg.Port))),
		Path: "/" + cfg.Database, RawQuery: "sslmode=disable"}
	s := u.String()
	at := strings.Index(s, "@")
	return s[:at] + ":<password>" + s[at:]
}

// runDoctor runs the checks in order; a check whose prerequisite failed is skipped.
func runDoctor(ctx context.Context, in doctorInputs) []doctorCheck {
	var out []doctorCheck
	add := func(name, status, detail, fix string) { out = append(out, doctorCheck{name, status, detail, fix}) }
	skip := func(name, after string) { add(name, checkSkip, "skipped: "+after+" did not pass", "") }

	// 1. lab_endpoint
	endpointOK := false
	cfg, err := pgx.ParseConfig(in.dsn)
	if err == nil {
		var port uint16
		if port, err = golden.LabPort(in.port); err == nil {
			err = golden.CheckLabConfig(cfg, port)
		}
	}
	if err != nil {
		add("lab_endpoint", checkFail, err.Error(), "point --lab-dsn or $"+EnvLabDSN+" at the local lab: postgres://postgres:<password>@127.0.0.1:<lab port>/postgres?sslmode=disable (set --lab-port or $"+golden.LabPortEnv+" when the lab is not on the default port)")
	} else {
		endpointOK = true
		add("lab_endpoint", checkPass, fmt.Sprintf("%s:%d/%s", cfg.Host, cfg.Port, cfg.Database), "")
	}

	// 2. lab_connect
	var lab labInspector
	if !endpointOK {
		skip("lab_connect", "lab_endpoint")
	} else if lab, err = in.connect(ctx, in.dsn, in.port); err != nil {
		lab = nil
		add("lab_connect", checkFail, err.Error(), labUpFix(in))
	} else {
		defer lab.Close()
		add("lab_connect", checkPass, "connected as "+cfg.User, "")
	}

	// 3. server_version
	if lab == nil {
		skip("server_version", "lab_connect")
	} else if v, err := lab.ServerVersionNum(ctx); err != nil {
		add("server_version", checkFail, err.Error(), "check the lab server log: docker logs "+labContainer)
	} else if detail := fmt.Sprintf("PostgreSQL %d (server_version_num %d)", v/10000, v); v < 140000 || v >= 190000 {
		add("server_version", checkWarn, detail+"; supported: 14 to 18", "run the lab on PostgreSQL 14 to 18 (the documented lab uses the image postgres:17)")
	} else {
		add("server_version", checkPass, detail, "")
	}

	// The template is read early: lab init keeps a valid one and needs --force only past an invalid one.
	var tmpl labTemplate
	tmplFound, tmplErr := false, error(nil)
	if lab != nil {
		tmpl, tmplFound, tmplErr = lab.Template(ctx, in.template)
	}
	force := tmplFound && (!tmpl.IsTemplate || tmpl.AllowConn)

	// 4. lab_config
	var lc golden.LabConfig
	configOK := false
	if st, err := os.Stat(in.cfgPath); err != nil {
		add("lab_config", checkFail, err.Error(), labInitFix(in, force))
	} else if perm := st.Mode().Perm(); runtime.GOOS != "windows" && perm&0o077 != 0 {
		add("lab_config", checkFail, fmt.Sprintf("%s has mode %04o: readable by group or others (want 0600)", in.cfgPath, perm), "chmod 600 "+shellQuote(in.cfgPath))
	} else if lc, err = golden.LoadLabConfig(in.cfgPath); err != nil {
		// lab init reloads this file and stops on the same error: move it aside first.
		add("lab_config", checkFail, err.Error(), "mv "+shellQuote(in.cfgPath)+" "+shellQuote(in.cfgPath+".bak")+" && "+labInitFix(in, force))
	} else {
		configOK = true
		add("lab_config", checkPass, in.cfgPath, "")
	}

	// 5. lab_roles
	switch {
	case lab == nil:
		skip("lab_roles", "lab_connect")
	case !configOK:
		skip("lab_roles", "lab_config")
	default:
		var problems []string
		for _, c := range []golden.Credential{lc.Rehearse, lc.Probe} {
			if p := roleProblem(ctx, lab, c); p != "" {
				problems = append(problems, p)
			}
		}
		if len(problems) > 0 {
			add("lab_roles", checkFail, strings.Join(problems, "; "), labInitFix(in, force))
		} else {
			add("lab_roles", checkPass, lc.Rehearse.User+", "+lc.Probe.User+": least privilege, log in", "")
		}
	}

	// 6. template, 7. disk
	switch {
	case lab == nil:
		skip("template", "lab_connect")
	case tmplErr != nil:
		add("template", checkFail, tmplErr.Error(), "check the lab server log: docker logs "+labContainer)
	case !tmplFound:
		add("template", checkFail, fmt.Sprintf("database %q does not exist", in.template), labInitFix(in, false))
	case !tmpl.IsTemplate || tmpl.AllowConn:
		add("template", checkFail, fmt.Sprintf("%q is not a sealed lab template (datistemplate=%t, datallowconn=%t; want true, false)", in.template, tmpl.IsTemplate, tmpl.AllowConn), labInitFix(in, true))
	default:
		add("template", checkPass, fmt.Sprintf("%s, %s", in.template, humanBytes(tmpl.Size)), "")
	}
	if out[len(out)-1].Status != checkPass {
		skip("disk", "template")
	} else {
		add("disk", checkSkip, fmt.Sprintf("pgairlock cannot see the server's free disk space; each clone needs about %s free on the lab data volume", humanBytes(tmpl.Size)),
			"docker exec "+labContainer+" df -h /var/lib/postgresql/data")
	}
	return out
}

func roleProblem(ctx context.Context, lab labInspector, c golden.Credential) string {
	r, ok, err := lab.Role(ctx, c.User)
	switch {
	case err != nil:
		return c.User + ": " + err.Error()
	case !ok:
		return c.User + ": role does not exist"
	}
	var bad []string
	for _, a := range []struct {
		bad  bool
		name string
	}{{!r.Login, "NOLOGIN"}, {r.Superuser, "SUPERUSER"}, {r.CreateDB, "CREATEDB"}, {r.CreateRole, "CREATEROLE"},
		{r.Replication, "REPLICATION"}, {r.BypassRLS, "BYPASSRLS"}, {r.Inherit, "INHERIT"}} {
		if a.bad {
			bad = append(bad, a.name)
		}
	}
	if len(r.MemberOf) > 0 {
		bad = append(bad, "member of "+strings.Join(r.MemberOf, ","))
	}
	if len(bad) > 0 {
		return c.User + ": " + strings.Join(bad, " ")
	}
	if err := lab.Login(ctx, c.User, c.Password); err != nil {
		return c.User + ": cannot log in with the configured password: " + err.Error()
	}
	return ""
}

func humanBytes(n int64) string {
	f, units := float64(n), []string{"B", "KiB", "MiB", "GiB", "TiB"}
	i := 0
	for ; f >= 1024 && i < len(units)-1; i++ {
		f /= 1024
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

// pgxLab is labInspector over the admin connection.
type pgxLab struct{ conn *pgx.Conn }

func (l pgxLab) Close() { _ = l.conn.Close(context.Background()) }

func (l pgxLab) ServerVersionNum(ctx context.Context) (n int, err error) {
	err = l.conn.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&n)
	return n, err
}

func (l pgxLab) Role(ctx context.Context, name string) (r labRole, ok bool, err error) {
	err = l.conn.QueryRow(ctx, `SELECT rolcanlogin, rolsuper, rolcreatedb, rolcreaterole, rolreplication, rolbypassrls, rolinherit,
		ARRAY(SELECT g.rolname::text FROM pg_auth_members m JOIN pg_roles g ON g.oid = m.roleid WHERE m.member = r.oid ORDER BY 1)
		FROM pg_roles r WHERE rolname = $1`, name).
		Scan(&r.Login, &r.Superuser, &r.CreateDB, &r.CreateRole, &r.Replication, &r.BypassRLS, &r.Inherit, &r.MemberOf)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, false, nil
	}
	return r, err == nil, err
}

func (l pgxLab) Template(ctx context.Context, name string) (t labTemplate, ok bool, err error) {
	err = l.conn.QueryRow(ctx, `SELECT datistemplate, datallowconn, pg_database_size(oid) FROM pg_database WHERE datname = $1`, name).
		Scan(&t.IsTemplate, &t.AllowConn, &t.Size)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, false, nil
	}
	return t, err == nil, err
}

// Login connects as user to the admin connection's endpoint (already checked
// by the lab guard) and the maintenance database, then disconnects.
func (l pgxLab) Login(ctx context.Context, user, password string) error {
	cfg := l.conn.Config().Copy()
	cfg.User, cfg.Password = user, password
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return err
	}
	return c.Close(ctx)
}

func doctorCommand(d *Deps) *cobra.Command {
	var lo labOptions
	var asJSON bool
	c := &cobra.Command{
		Use:   "doctor",
		Short: "Check the lab read-only (endpoint, connection, version, config, roles, template) and print a fix for each problem",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			start := d.Now()
			lo.resolve(d)
			cfgPath := lo.labConfig
			if cfgPath == "" {
				cfgPath = d.Getenv(golden.EnvLabConfig)
			}
			if cfgPath == "" {
				cfgPath = golden.DefaultLabConfigPath()
			}
			checks := runDoctor(cmd.Context(), doctorInputs{dsn: lo.dsn, port: lo.port, cfgPath: cfgPath, template: lo.template, connect: doctorConnect,
				dsnFlag: cmd.Flags().Changed("lab-dsn"), portFlag: cmd.Flags().Changed("lab-port")})
			data := doctorData{Checks: checks}
			env := envelope.OK(&data)
			for _, ch := range checks {
				if ch.Status == checkFail {
					data.Failed++
				}
				if ch.Fix != "" {
					env.Recovery = append(env.Recovery, ch.Name+": "+ch.Fix)
				}
			}
			code := envelope.ExitOK
			env.NextAction = "The lab is ready: pgairlock rehearse --file V1__change.sql."
			if data.Failed > 0 {
				code = envelope.ExitEnvironment
				env.NextAction = "Apply the fixes in order, then run pgairlock doctor again."
			}
			return emit(d, asJSON, start, env, code, func(w io.Writer) {
				for _, ch := range checks {
					fmt.Fprintf(w, "%-15s %-5s %s\n", ch.Name, ch.Status, ch.Detail)
				}
				if len(env.Recovery) > 0 {
					fmt.Fprintln(w, "\nfixes:")
					for _, r := range env.Recovery {
						fmt.Fprintln(w, "  "+r)
					}
				}
			})
		},
	}
	lo.registerLab(c)
	c.Flags().BoolVar(&asJSON, "json", false, "print the JSON envelope")
	return c
}
