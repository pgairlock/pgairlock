// Package cli implements the pgairlock command line. `pgairlock admin` is the
// only way to manage teams, users and roles: it talks to the state database
// directly with the operator's credentials, and has no HTTP equivalent.
package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/pgairlock/pgairlock/internal/auth"
	"github.com/pgairlock/pgairlock/internal/envelope"
	"github.com/pgairlock/pgairlock/internal/store"
)

// EnvDatabaseURL is the default state database DSN.
const EnvDatabaseURL = "PGAIRLOCK_DATABASE_URL"

// Deps are the process boundaries, injectable for tests.
type Deps struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	OSUser         string
	Now            func() time.Time
	Getenv         func(string) string
	Version        string
	OnListen       func(addr string) // serve: called with the bound address (tests)
}

func (d *Deps) defaults() {
	if d.Stdin == nil {
		d.Stdin = os.Stdin
	}
	if d.Stdout == nil {
		d.Stdout = os.Stdout
	}
	if d.Stderr == nil {
		d.Stderr = os.Stderr
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Getenv == nil {
		d.Getenv = os.Getenv
	}
	if d.OSUser == "" {
		if u, err := user.Current(); err == nil {
			d.OSUser = u.Username
		} else {
			d.OSUser = "unknown"
		}
	}
	if d.Version == "" {
		d.Version = "dev"
	}
}

// usageError marks errors that exit 2.
type usageError struct{ error }

func usagef(format string, a ...any) error { return usageError{fmt.Errorf(format, a...)} }

// Root returns the full command tree, including cobra's help and completion
// commands, without running anything. The docs generator and the docs tests
// read commands and flags from it.
func Root(d Deps) *cobra.Command {
	d.defaults()
	root := newRoot(&d)
	root.InitDefaultHelpFlag()
	root.InitDefaultVersionFlag()
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	return root
}

// newRoot builds the command tree for d.
func newRoot(d *Deps) *cobra.Command {
	root := &cobra.Command{Use: "pgairlock", SilenceUsage: true, SilenceErrors: true}
	root.SetIn(d.Stdin)
	root.SetOut(d.Stdout)
	root.SetErr(d.Stderr)
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageError{err} })
	root.Version = d.Version // --version prints the same line as `pgairlock version`
	root.SetVersionTemplate("pgairlock {{.Version}}\n")
	root.AddCommand(&cobra.Command{Use: "version", Short: "Print the version", Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			_, err := fmt.Fprintln(c.OutOrStdout(), "pgairlock", d.Version)
			return err
		}})
	root.AddCommand(adminCommand(d), serveCommand(d), labCommand(d))
	root.AddCommand(productCommands(d)...)
	return root
}

// Run executes args (without the program name) and returns the exit code.
func Run(ctx context.Context, args []string, d Deps) int {
	d.defaults()
	root := newRoot(&d)
	root.SetArgs(args)

	cmd, err := root.ExecuteContextC(ctx)
	if err == nil {
		return envelope.ExitOK
	}
	var ec exitCode
	if errors.As(err, &ec) { // output already written by the command
		return int(ec)
	}
	var ue usageError
	if errors.As(err, &ue) || isCobraUsage(err) {
		// Product flags are local: admin, serve and MCP do not opt into envelopes.
		asJSON := productJSONRequested(cmd, args)
		format, _ := cmd.Flags().GetString("format")
		if asJSON || (cmd.Name() == "lint" && format == "json") {
			emitErr := emit(&d, true, d.Now(), failEnv(envelope.CodeUsage, err.Error(),
				"See "+cmd.CommandPath()+" --help and fix the arguments."), envelope.ExitUsage, nil)
			if !errors.As(emitErr, &ec) {
				fmt.Fprintln(d.Stderr, "error:", emitErr)
				return envelope.ExitEnvironment
			}
		} else {
			fmt.Fprintln(d.Stderr, "error:", err)
		}
		return envelope.ExitUsage
	}
	fmt.Fprintln(d.Stderr, "error:", err)
	return envelope.ExitEnvironment
}

func isCobraUsage(err error) bool {
	m := err.Error()
	return strings.HasPrefix(m, "unknown command") || strings.Contains(m, "accepts ") ||
		strings.Contains(m, "requires at least") || strings.Contains(m, "required flag")
}

func adminCommand(d *Deps) *cobra.Command {
	var dsn string
	admin := &cobra.Command{Use: "admin", RunE: groupRun, Short: "Manage teams, users, roles and tokens on the state database (no HTTP equivalent)"}
	admin.PersistentFlags().StringVar(&dsn, "database-url", "", "state database DSN (default $"+EnvDatabaseURL+")")
	actor := func(c *cobra.Command) store.Actor {
		return store.Actor{Kind: store.ActorAdminCLI, Name: "admin_cli:" + d.OSUser}
	}
	resolveDSN := func() (string, error) {
		if dsn == "" {
			dsn = d.Getenv(EnvDatabaseURL)
		}
		if dsn == "" {
			return "", usagef("no state database: pass --database-url or set %s", EnvDatabaseURL)
		}
		return dsn, nil
	}
	withStore := func(fn func(c *cobra.Command, s *store.Store, args []string) error) func(*cobra.Command, []string) error {
		return func(c *cobra.Command, args []string) error {
			u, err := resolveDSN()
			if err != nil {
				return err
			}
			s, err := store.Open(c.Context(), u, store.Options{})
			if err != nil {
				return err
			}
			defer s.Close()
			return fn(c, s, args)
		}
	}
	out := func(c *cobra.Command, format string, a ...any) { fmt.Fprintf(c.OutOrStdout(), format, a...) }

	admin.AddCommand(&cobra.Command{Use: "migrate", Short: "Apply state database migrations", Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			u, err := resolveDSN()
			if err != nil {
				return err
			}
			return store.Migrate(c.Context(), u)
		}})

	team := &cobra.Command{Use: "team", Short: "Teams", RunE: groupRun}
	team.AddCommand(&cobra.Command{Use: "create <name>", Args: cobra.ExactArgs(1),
		RunE: withStore(func(c *cobra.Command, s *store.Store, args []string) error {
			t, err := s.CreateTeam(c.Context(), actor(c), args[0])
			if err == nil {
				out(c, "team %d %s\n", t.ID, t.Name)
			}
			return err
		})})
	team.AddCommand(&cobra.Command{Use: "list", Args: cobra.NoArgs,
		RunE: withStore(func(c *cobra.Command, s *store.Store, _ []string) error {
			ts, err := s.ListTeams(c.Context())
			for _, t := range ts {
				out(c, "%d\t%s\n", t.ID, t.Name)
			}
			return err
		})})
	admin.AddCommand(team)

	var passwordStdin bool
	userCmd := &cobra.Command{Use: "user", Short: "Users", RunE: groupRun}
	create := &cobra.Command{Use: "create <email>", Args: cobra.ExactArgs(1),
		RunE: withStore(func(c *cobra.Command, s *store.Store, args []string) error {
			if !passwordStdin {
				return usagef("the password is read only from stdin: pass --password-stdin")
			}
			line, err := bufio.NewReader(c.InOrStdin()).ReadString('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
			pw := strings.TrimRight(line, "\r\n")
			if pw == "" {
				return usagef("empty password on stdin")
			}
			h, err := auth.HashPassword(pw)
			if err != nil {
				return err
			}
			u, err := s.CreateUser(c.Context(), actor(c), args[0], h)
			if err == nil {
				out(c, "user %d %s\n", u.ID, u.Email)
			}
			return err
		})}
	create.Flags().BoolVar(&passwordStdin, "password-stdin", false, "read the password from the first line of stdin")
	userCmd.AddCommand(create)
	userCmd.AddCommand(&cobra.Command{Use: "disable <email>", Args: cobra.ExactArgs(1),
		RunE: withStore(func(c *cobra.Command, s *store.Store, args []string) error {
			u, err := s.UserByEmail(c.Context(), args[0])
			if err != nil {
				return lookupErr("user", args[0], err)
			}
			return s.DisableUser(c.Context(), actor(c), u.ID)
		})})
	admin.AddCommand(userCmd)

	userTeam := func(c *cobra.Command, s *store.Store, email, teamName string) (store.User, store.Team, error) {
		u, err := s.UserByEmail(c.Context(), email)
		if err != nil {
			return u, store.Team{}, lookupErr("user", email, err)
		}
		t, err := s.TeamByName(c.Context(), teamName)
		if err != nil {
			return u, t, lookupErr("team", teamName, err)
		}
		return u, t, nil
	}
	grant := func(c *cobra.Command, s *store.Store, email, teamName, role string) error {
		if role != store.RoleDeveloper && role != store.RoleDBA {
			return usagef("role must be %s or %s", store.RoleDeveloper, store.RoleDBA)
		}
		u, t, err := userTeam(c, s, email, teamName)
		if err != nil {
			return err
		}
		return s.AddMember(c.Context(), actor(c), u.ID, t.ID, role)
	}
	revoke := func(c *cobra.Command, s *store.Store, email, teamName string) error {
		u, t, err := userTeam(c, s, email, teamName)
		if err != nil {
			return err
		}
		return s.RemoveMember(c.Context(), actor(c), u.ID, t.ID)
	}

	var role string
	member := &cobra.Command{Use: "member", Short: "Team memberships (roles)", RunE: groupRun}
	add := &cobra.Command{Use: "add <email> <team>", Args: cobra.ExactArgs(2),
		RunE: withStore(func(c *cobra.Command, s *store.Store, args []string) error {
			return grant(c, s, args[0], args[1], role)
		})}
	add.Flags().StringVar(&role, "role", "", "developer | dba")
	_ = add.MarkFlagRequired("role")
	member.AddCommand(add, &cobra.Command{Use: "remove <email> <team>", Args: cobra.ExactArgs(2),
		RunE: withStore(func(c *cobra.Command, s *store.Store, args []string) error { return revoke(c, s, args[0], args[1]) })})
	admin.AddCommand(member)

	// The authz spec's spelling of the same operations.
	roleCmd := &cobra.Command{Use: "role", RunE: groupRun, Short: "Grant or revoke a team role (same as member add/remove)"}
	roleCmd.AddCommand(&cobra.Command{Use: "grant <email> <team> developer|dba", Args: cobra.ExactArgs(3),
		RunE: withStore(func(c *cobra.Command, s *store.Store, args []string) error {
			return grant(c, s, args[0], args[1], args[2])
		})},
		&cobra.Command{Use: "revoke <email> <team>", Args: cobra.ExactArgs(2),
			RunE: withStore(func(c *cobra.Command, s *store.Store, args []string) error { return revoke(c, s, args[0], args[1]) })})
	admin.AddCommand(roleCmd)

	project := &cobra.Command{Use: "project", Short: "Projects", RunE: groupRun}
	project.AddCommand(&cobra.Command{Use: "create <team> <name>", Args: cobra.ExactArgs(2),
		RunE: withStore(func(c *cobra.Command, s *store.Store, args []string) error {
			t, err := s.TeamByName(c.Context(), args[0])
			if err != nil {
				return lookupErr("team", args[0], err)
			}
			p, err := s.CreateProject(c.Context(), actor(c), t.ID, args[1])
			if err == nil {
				out(c, "project %d %s/%s\n", p.ID, t.Name, p.Name)
			}
			return err
		})})
	admin.AddCommand(project)

	var owner, projectRef, scope, name string
	var expires time.Duration
	token := &cobra.Command{Use: "token", Short: "API tokens", RunE: groupRun}
	tcreate := &cobra.Command{Use: "create", Short: "Create a token; the value is printed once and never stored", Args: cobra.NoArgs,
		RunE: withStore(func(c *cobra.Command, s *store.Store, _ []string) error {
			if scope != store.ScopeHuman && scope != store.ScopeAgentPropose {
				return usagef("scope must be %s or %s", store.ScopeHuman, store.ScopeAgentPropose)
			}
			teamName, projName, ok := strings.Cut(projectRef, "/")
			if !ok || teamName == "" || projName == "" {
				return usagef("--project must be <team>/<project>")
			}
			now := d.Now()
			exp := now.Add(expires)
			if err := auth.ValidateTokenExpiry(exp, now); err != nil {
				return usageError{err}
			}
			u, t, err := userTeam(c, s, owner, teamName)
			if err != nil {
				return err
			}
			p, err := s.ProjectByName(c.Context(), t.ID, projName)
			if err != nil {
				return lookupErr("project", projectRef, err)
			}
			roles, err := s.Roles(c.Context(), u.ID)
			if err != nil {
				return err
			}
			if roles[t.ID] == "" {
				return usagef("%s is not a member of team %s", owner, teamName)
			}
			value, hash, err := auth.NewToken()
			if err != nil {
				return err
			}
			if _, err := s.CreateToken(c.Context(), actor(c), store.TokenInput{OwnerID: u.ID, ProjectID: p.ID, Scope: scope,
				Name: name, Hash: hash, ExpiresAt: exp}); err != nil {
				return err
			}
			out(c, "%s\n", value)
			return nil
		})}
	tcreate.Flags().StringVar(&owner, "owner", "", "owner email (a member of the project's team)")
	tcreate.Flags().StringVar(&projectRef, "project", "", "<team>/<project>")
	tcreate.Flags().StringVar(&scope, "scope", "", "human | agent:propose")
	tcreate.Flags().StringVar(&name, "name", "", "label")
	tcreate.Flags().DurationVar(&expires, "expires", 30*24*time.Hour, "lifetime (max 2160h)")
	for _, f := range []string{"owner", "project", "scope"} {
		_ = tcreate.MarkFlagRequired(f)
	}
	token.AddCommand(tcreate)
	admin.AddCommand(token)
	return admin
}

// groupRun is the RunE of command groups: help without arguments, usage error
// for an unknown subcommand (cobra would otherwise print help and exit 0).
func groupRun(c *cobra.Command, args []string) error {
	if len(args) > 0 {
		return usagef("unknown command %q for %q", args[0], c.CommandPath())
	}
	return c.Help()
}

func lookupErr(kind, name string, err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return usagef("%s %q not found", kind, name)
	}
	return err
}
