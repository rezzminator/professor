package modelcost

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/pricing"
)

// Window is how long a fetched or confirmed table stays current.
const Window = 24 * time.Hour

// The refresh statuses.
const (
	StatusCurrent   = "current"
	StatusRefreshed = "refreshed"
	StatusFailed    = "failed"
	StatusOffline   = "offline"
)

// Options configure one refresh. ConfigPath is the pfm.config.json whose
// sibling pfm.prices.json is merged ("" for none); Offline is
// paths.EnvPricesOffline set; a nil Fetch fetches the publishers' pages;
// Binary identifies the binary that parses (nil for this executable,
// ThisBinary), asked only when a stamp is judged or written.
type Options struct {
	Home, ConfigPath string
	Force, Offline   bool
	Clock            clock.Clock
	Fetch            func(context.Context) ([]Catalog, error)
	Binary           func() (string, error)
}

// executable is the file a process was started from, read at startup: its
// path, its file info, or why neither could be read.
type executable struct {
	path string
	info os.FileInfo
	err  error
}

// startedAs is this process's executable as it was at startup, so a binary
// renamed over its path later (a host install) is never taken for this one.
var startedAs = func() executable {
	path, err := os.Executable()
	if err != nil {
		return executable{err: fmt.Errorf("this binary's identity: %w", err)}
	}
	info, err := os.Stat(path)
	if err != nil {
		return executable{path: path, err: fmt.Errorf("this binary's identity: %w", err)}
	}
	return executable{path: path, info: info}
}()

var thisBinary = sync.OnceValues(func() (string, error) { return identify(startedAs) })

// identify is the sha256 of exe's bytes, refused when the file at its path is
// no longer the one the process started from.
func identify(exe executable) (string, error) {
	if exe.err != nil {
		return "", exe.err
	}
	file, err := os.Open(exe.path)
	if err != nil {
		return "", fmt.Errorf("this binary's identity: %w", err)
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return "", fmt.Errorf("this binary's identity: stat %s: %w", exe.path, err)
	}
	if !os.SameFile(exe.info, info) || info.Size() != exe.info.Size() || !info.ModTime().Equal(exe.info.ModTime()) {
		return "", fmt.Errorf("this binary's identity: %s was replaced after this process started", exe.path)
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", fmt.Errorf("this binary's identity: read %s: %w", exe.path, err)
	}
	return fmt.Sprintf("exe-sha256:%x", hash.Sum(nil)), nil
}

// ThisBinary is the identity of the running executable, the sha256 of its
// bytes: two builds of one version differ, and a rebuilt binary is a new
// parser. Its error is an executable that could not be read, or one replaced
// on disk after this process started.
func ThisBinary() (string, error) {
	return thisBinary()
}

// MachineOptions are the options a command refreshes the machine's table
// with: the runtime's home and config, the offline switch, the real clock and
// the HTTP fetcher. pfm model-cost and pfm tokens both load through them.
func MachineOptions(runtime config.Runtime) Options {
	return Options{
		Home:       runtime.Paths.Home,
		ConfigPath: runtime.Config.Path,
		Offline:    paths.PricesOffline(),
		Clock:      clock.Real,
		Fetch:      NewFetcher(nil, nil).Fetch,
	}
}

// Result is what one refresh did. Err is a failed fetch or derivation;
// Changed and Persisted, PersistErr and a stamp write's StampErr describe a
// refreshed table; Carried names the models the fetched pages priced but the
// parser could not fold, whose previously served rows stayed; StampErr also
// carries an unreadable stamp; CheckedAt is the check that confirmed the state
// file, zero when none applies.
type Result struct {
	Status               string
	Err                  error
	Changed, Persisted   bool
	PersistErr, StampErr error
	Carried              []string
	CheckedAt            time.Time
}

// Refresh brings the state file (paths.PricesStatePath) up to date at most
// once per Window and serves the result with the override merged; it never
// reads or writes the Professor clone. Offline fetches nothing, --force
// included; a state file this binary confirmed less than a Window ago is
// current. A stamp another binary wrote, or one naming no binary, is stale: a
// refresh just before a host install never keeps the old parse. Otherwise both
// pages are fetched and the state file rewritten only when it is missing, is
// not the served table, or its rows or sources changed, the check recorded in
// the stamp either way. A failed
// fetch serves the loaded table. The error is either a published table that
// cannot be loaded (no Prices at all) or a *pricing.OverrideError, returned
// beside the published table served without the override; the Result is
// meaningful either way.
func Refresh(ctx context.Context, options Options) (pricing.Prices, Result, error) {
	ticker := options.Clock
	if ticker == nil {
		ticker = clock.Real
	}
	published, err := pricing.LoadPublished(options.Home)
	if err != nil {
		return pricing.Prices{}, Result{}, err
	}
	stamp, stampErr := pricing.ReadStamp(options.Home)
	result := Result{StampErr: stampErr}
	confirmed := stampErr == nil && stamp.Matches(published.FileBytes)
	if confirmed {
		result.CheckedAt = stamp.At
	}
	identity := options.Binary
	if identity == nil {
		identity = ThisBinary
	}
	var binaryErr error
	binary := func() string {
		id, err := identity()
		if err != nil {
			binaryErr = err
		}
		return id
	}
	now := ticker.Now().UTC()
	served, origin := published.Table, published.Origin
	switch {
	case options.Offline:
		result.Status = StatusOffline
	case !options.Force && confirmed && within(stamp.At, now) && stamp.By(binary()):
		result.Status = StatusCurrent
	default:
		served, origin = refreshNow(ctx, options, published, binary, now, &result)
	}
	switch {
	case binaryErr == nil:
	case result.StampErr == nil:
		result.StampErr = binaryErr
	default:
		result.StampErr = fmt.Errorf("%w; %w", result.StampErr, binaryErr)
	}
	// An invalid override returns its error beside the published table served
	// without it: a caller that can price by that table does.
	prices, err := pricing.ServeTable(served, origin, options.ConfigPath)
	return prices, result, err
}

// PriceDocument is the --json document of a served table and the refresh that
// served it; model names a single-model lookup ("" for every row).
func PriceDocument(prices pricing.Prices, result Result, model string, rows []pricing.Row) pricing.Document {
	doc := pricing.Document{
		Version: prices.Version, FetchedAt: prices.FetchedAt, Sources: prices.Sources, ServedFrom: prices.From,
		File: prices.File, FileError: errorText(prices.FileError), Override: prices.Override, Model: model, Rows: rows,
		Billing: &prices.Billing,
		Refresh: pricing.RefreshReport{
			Status: result.Status, Error: errorText(result.Err),
			StampError: errorText(result.StampErr),
		},
	}
	if !result.CheckedAt.IsZero() {
		doc.CheckedAt = result.CheckedAt.UTC().Format(time.RFC3339Nano)
	}
	doc.Refresh.Carried = result.Carried
	if result.Status == StatusRefreshed {
		changed, persisted := result.Changed, result.Persisted
		doc.Refresh.Changed, doc.Refresh.Persisted = &changed, &persisted
		doc.Refresh.PersistError = errorText(result.PersistErr)
	}
	return doc
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// within reports whether at is less than a Window before now; a time after
// now (a clock behind the one that wrote it) is no check.
func within(at, now time.Time) bool {
	age := now.Sub(at)
	return age >= 0 && age < Window
}

// refreshNow fetches, derives and persists; it returns the table to serve.
func refreshNow(
	ctx context.Context,
	options Options,
	published pricing.Published,
	binary func() string,
	now time.Time,
	result *Result,
) (pricing.Table, pricing.Origin) {
	fetch := options.Fetch
	if fetch == nil {
		fetch = NewFetcher(nil, options.Clock).Fetch
	}
	catalogs, err := fetch(ctx)
	var fresh pricing.Table
	if err == nil {
		fresh, result.Carried, err = Derive(catalogs, now.Format(time.RFC3339), published.Rows)
	}
	if err != nil {
		result.Status, result.Err = StatusFailed, err
		return published.Table, published.Origin
	}
	result.Status = StatusRefreshed
	// Compared with the served table: a state file older than the seed is not
	// what this machine prices by, so rates equal to it are still a change.
	result.Changed = !pricing.SameRates(published.Table, fresh)
	file := paths.PricesStatePath(options.Home)
	origin := pricing.Origin{From: pricing.FromFetch, File: published.File, FileError: published.FileError}
	content := published.FileBytes
	if published.FileTable == nil || result.Changed || published.From != pricing.FromFile {
		written, err := pricing.WriteFile(file, fresh)
		if err != nil {
			result.PersistErr = err
			return fresh, origin
		}
		content = written
	} else {
		fresh = *published.FileTable
	}
	result.Persisted = true
	origin.From, origin.File, origin.FileError = pricing.FromFile, file, nil
	if err := pricing.WriteStamp(options.Home, now, content, binary()); err != nil {
		result.StampErr = err
	} else {
		result.StampErr, result.CheckedAt = nil, now
	}
	return fresh, origin
}
