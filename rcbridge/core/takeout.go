// SPDX-FileCopyrightText: 2026 MesDrives contributors
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"archive/zip"
	"compress/flate"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rcbridge"
)

// Copies the photos of Google Photos to a folder in a cloud. Google doesn't let
// other apps read them, but creates zip files with everything in it. They can be
// on the device or in any cloud, for example in Google Drive. They are only read.
//
// This can be interrupted at any time. What was already copied is found again by
// its name and its size.

const (
	takeoutURL      = "https://takeout.google.com/"
	takeoutDir      = "google-photos"
	takeoutInterval = 15 * time.Minute
	takeoutRetry    = 5 * time.Minute
	takeoutLoaders  = 3
	// Something is wrong with the connection or with the cloud.
	takeoutMaxFailures = 4
	// The list of files that are damaged is only an example if there are many.
	takeoutMaxBad = 50
	// Google shortens longer names, also the ones of the files with the details.
	takeoutNameLength = 45
	maxSidecarSize    = 1 << 20
)

var (
	// The language of the folder depends on the account.
	takeoutPath = regexp.MustCompile(`(?i)^(?:[^/]+/)?[^/]*google[^/]*(?:photo|foto)[^/]*/(?:([^/]+)/)?([^/]+)$`)
	// "Photos de 2023" contains everything, also what is in an album.
	takeoutYear = regexp.MustCompile(`(?i)^(?:photos?|fotos?|foto's)\b.*\b(?:18|19|20)[0-9]{2}$`)
	// What the user has deleted.
	takeoutTrash = regexp.MustCompile(`(?i)^(?:corbeille|trash|bin|papierkorb|papelera|cestino|prullenbak)(?:\([0-9]+\))?$`)
	takeoutOther = regexp.MustCompile(`(?i)^(?:archives?|sans titre|untitled|failed videos|.*vidéos.*échou.*)(?:\([0-9]+\))?$`)
	takeoutPart  = regexp.MustCompile(`^(.*-)([0-9]{3,})\.zip$`)
	// "IMG(1).jpg" belongs to "IMG.jpg(1).json".
	takeoutNumber = regexp.MustCompile(`^(.*)\(([0-9]+)\)(\.[^.()]*)?$`)
	takeoutEdited = regexp.MustCompile(`(?i)-(?:edited|modifié|modifi.{1,3}|bearbeitet|editado|modificato|bewerkt)(\([0-9]+\))?(\.[^.]*)$`)
)

type googleState struct {
	Active bool   `json:"active"`
	Source string `json:"source"`
	Target string `json:"target"`
	Albums bool   `json:"albums"`
	// The result. Files that were already there are known.
	Finished int64    `json:"finished"`
	Copied   int      `json:"copied"`
	Known    int      `json:"known"`
	Damaged  int      `json:"damaged"`
	Bad      []string `json:"bad"`
}

type googleStatus struct {
	googleState
	Running bool `json:"running"`
	// Opening the files and comparing takes a while.
	Preparing bool  `json:"preparing"`
	Done      int   `json:"done"`
	Todo      int   `json:"todo"`
	Bytes     int64 `json:"bytes"`
	Total     int64 `json:"total"`
	// "wifi" or "paused" if something isn't copied yet because of that.
	Waiting  string            `json:"waiting"`
	Failures []transferFailure `json:"failures"`
}

// The contents of all zip files.
type takeout struct {
	media  *media
	closer []io.Closer
	// Every photo is only in there once.
	files []takeoutFile
	// The keys of the photos in them.
	albums map[string][]string
	// The files with the details, by folder, number, and name.
	details map[[3]string]*zip.File
	// The same by the name of the photo without its extension.
	stems map[[3]string]*zip.File
	zips  int
	// Names of zip files that seem to be missing.
	missing  []string
	failures []transferFailure
}

type takeoutFile struct {
	file   *zip.File
	folder string
	name   string
	key    string
	// This is nil if there are none.
	details *zip.File
	// Damaged files and interrupted connections look similar.
	local bool
}

func (f takeoutFile) size() int64 { return int64(f.file.UncompressedSize64) }

// The name that the photo had before Google has added a number.
func splitNumber(name string) (string, string) {
	if m := takeoutNumber.FindStringSubmatch(name); m != nil {
		return m[1] + m[3], m[2]
	}
	return name, ""
}

// The name of the details ends with this, but it is often shortened.
const takeoutDetailsSuffix = ".supplemental-metadata"

func (t *takeout) addDetails(folder string, name string, file *zip.File) {
	base, number := splitNumber(strings.ToLower(strings.TrimSuffix(name, path.Ext(name))))
	t.details[[3]string{folder, number, base}] = file
	for i, r := range base {
		if r == '.' {
			t.stems[[3]string{folder, number, base[:i]}] = file
		}
	}
}

// Returns the details of a file and whether Google has added a number to its name.
func (t *takeout) findDetails(folder string, name string) (*zip.File, bool) {
	name = strings.ToLower(name)
	find := func(name string, number string) *zip.File {
		full := name + takeoutDetailsSuffix
		for length := len(full); length >= min(len(name), takeoutNameLength); length-- {
			if file := t.details[[3]string{folder, number, full[:length]}]; file != nil {
				return file
			}
		}
		return nil
	}
	if file := find(name, ""); file != nil {
		return file, false
	}
	base, number := splitNumber(name)
	if number != "" {
		if file := find(base, number); file != nil {
			return file, true
		}
	}
	// A photo that was edited in Google Photos.
	if original := takeoutEdited.ReplaceAllString(name, "$1$2"); original != name {
		return t.findDetails(folder, original)
	}
	// The short video of a photo.
	if videoExtensions[extension(base)] {
		if file := t.stems[[3]string{folder, number, strings.TrimSuffix(base, path.Ext(base))}]; file != nil {
			return file, number != ""
		}
	}
	return nil, false
}

func (t *takeout) add(r *zip.Reader, known map[string]int, local bool) bool {
	isGoogle := false
	for _, file := range r.File {
		m := takeoutPath.FindStringSubmatch(file.Name)
		if m == nil || file.FileInfo().IsDir() {
			continue
		}
		isGoogle = true
		folder, name := m[1], m[2]
		switch extension(name) {
		case "json":
			t.addDetails(folder, name, file)
			continue
		case "html", "htm", "csv", "txt":
			continue
		}
		if takeoutTrash.MatchString(folder) || file.UncompressedSize64 == 0 {
			continue
		}
		key := fmt.Sprintf("%08x/%d", file.CRC32, file.UncompressedSize64)
		isYear := takeoutYear.MatchString(folder)
		if folder != "" && !isYear && !takeoutOther.MatchString(folder) && !slices.Contains(t.albums[folder], key) {
			t.albums[folder] = append(t.albums[folder], key)
		}
		added := takeoutFile{file: file, folder: folder, name: name, key: key, local: local}
		if i, ok := known[key]; !ok {
			known[key] = len(t.files)
			t.files = append(t.files, added)
		} else if isYear && !takeoutYear.MatchString(t.files[i].folder) {
			t.files[i] = added
		}
	}
	return isGoogle
}

func (t *takeout) close() {
	for _, closer := range t.closer {
		closer.Close()
	}
	t.media.close()
}

func (t *takeout) bytes() int64 {
	total := int64(0)
	for _, file := range t.files {
		total += file.size()
	}
	return total
}

func findZips(ctx context.Context, source string) ([]Item, error) {
	forget(source)
	items, err := until(ctx, func() ([]Item, error) { return list(source) })
	if err != nil {
		return nil, err
	}
	var zips []Item
	var inner string
	isOther := false
	for _, item := range items {
		if !item.Dir && extension(item.Name) == "zip" && !item.Hidden {
			zips = append(zips, item)
		} else if item.Dir && strings.EqualFold(item.Name, "Takeout") {
			inner = item.ID
		} else if strings.HasPrefix(item.Name, "takeout-") && slices.Contains([]string{"tgz", "gz"}, extension(item.Name)) {
			isOther = true
		}
	}
	if len(zips) == 0 && inner != "" {
		// Google creates this folder in Google Drive.
		forget(inner)
		if items, err = until(ctx, func() ([]Item, error) { return list(inner) }); err != nil {
			return nil, err
		}
		for _, item := range items {
			if !item.Dir && extension(item.Name) == "zip" {
				zips = append(zips, item)
			}
		}
	}
	if len(zips) == 0 && isOther {
		return nil, clearError("Ces fichiers sont au format .tgz. Refaites la demande à Google en choisissant le format .zip.")
	} else if len(zips) == 0 {
		return nil, clearError("Il n'y a aucun fichier .zip dans ce dossier. Choisissez celui où se trouvent les fichiers « takeout-….zip » de Google, sans les décompresser.")
	}
	slices.SortFunc(zips, func(a, b Item) int { return strings.Compare(a.Name, b.Name) })
	return zips, nil
}

// Google numbers the files. This can't notice if the last ones are missing.
func missingParts(zips []Item) []string {
	parts := map[string]map[int]bool{}
	for _, item := range zips {
		if m := takeoutPart.FindStringSubmatch(item.Name); m != nil {
			number, _ := strconv.Atoi(m[2])
			if parts[m[1]] == nil {
				parts[m[1]] = map[int]bool{}
			}
			parts[m[1]][number] = true
		}
	}
	missing := []string{}
	for prefix, numbers := range parts {
		last := 0
		for number := range numbers {
			last = max(last, number)
		}
		for i := 1; i < last && len(missing) < 20; i++ {
			if !numbers[i] {
				missing = append(missing, fmt.Sprintf("%s%03d.zip", prefix, i))
			}
		}
	}
	slices.Sort(missing)
	return missing
}

func (a *App) openTakeout(ctx context.Context, source string) (*takeout, error) {
	zips, err := findZips(ctx, source)
	if err != nil {
		return nil, err
	}
	t := &takeout{media: &media{app: a}, albums: map[string][]string{}, details: map[[3]string]*zip.File{},
		stems: map[[3]string]*zip.File{}, failures: []transferFailure{}, missing: missingParts(zips)}
	known := map[string]int{}
	found := false
	for _, item := range zips {
		if ctx.Err() != nil {
			break
		}
		r, err := until(ctx, func() (*zip.Reader, error) { return t.open(item) })
		if err != nil {
			if errors.Is(err, zip.ErrFormat) {
				err = clearError("Ce fichier est incomplet ou abîmé. Téléchargez-le de nouveau.")
			}
			t.failures = append(t.failures, transferFailure{item.Name, friendly(err)})
			continue
		}
		if t.add(r, known, isLocal(item.ID)) {
			found = true
			t.zips++
		}
	}
	if ctx.Err() != nil {
		t.close()
		return nil, ctx.Err()
	}
	if !found && len(t.failures) == 0 {
		t.close()
		return nil, clearError("Ces fichiers .zip ne contiennent pas de photos de Google Photos.")
	}
	return t, nil
}

func (t *takeout) open(item Item) (*zip.Reader, error) {
	if !isLocal(item.ID) {
		return zip.NewReader(&partReader{media: t.media, id: item.ID, size: item.Size}, item.Size)
	}
	file, err := openLocal(item.ID)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	t.closer = append(t.closer, file)
	return zip.NewReader(file, info.Size())
}

// When a photo was taken, as far as Google knows.
func readDetails(file *zip.File) (time.Time, error) {
	in, err := file.Open()
	if err != nil {
		return time.Time{}, err
	}
	defer in.Close()
	data, err := io.ReadAll(io.LimitReader(in, maxSidecarSize))
	if err != nil {
		return time.Time{}, err
	}
	var details struct {
		PhotoTakenTime struct{ Timestamp string }
	}
	if json.Unmarshal(data, &details) != nil {
		return time.Time{}, nil
	}
	seconds, err := strconv.ParseInt(details.PhotoTakenTime.Timestamp, 10, 64)
	if err != nil || seconds == 0 {
		return time.Time{}, nil
	}
	return time.Unix(seconds, 0), nil
}

// What the interface uses.

type google struct {
	app    *App
	temp   string
	worker *worker

	mutex    sync.Mutex
	status   googleStatus
	informed time.Time
	held     time.Time
}

func newGoogle(app *App) *google {
	g := &google{app: app, temp: filepath.Join(app.dir, takeoutDir)}
	g.worker = newWorker(takeoutInterval, takeoutRetry, g.run)
	// Only if the app was closed by force.
	os.RemoveAll(g.temp)
	return g
}

// What is in the files of Google, without copying anything.
func (g *google) look(source string) (any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	t, err := g.app.openTakeout(ctx, source)
	if err != nil {
		return nil, err
	}
	defer t.close()
	return params{"zips": t.zips, "photos": len(t.files), "bytes": t.bytes(), "albums": len(t.albums),
		"missing": t.missing, "failures": t.failures}, nil
}

func (g *google) start(source string, target string, albums bool) (any, error) {
	if source == "" {
		return nil, errCancelled
	}
	if target == "" || isLocal(target) {
		return nil, clearError("Choisissez un dossier dans un de vos clouds.")
	}
	if isAt(source, target) {
		return nil, clearError("Choisissez un autre dossier que celui des fichiers de Google.")
	}
	// The proposed folder may not exist yet.
	if !isRoot(target) {
		forget(parentID(target))
		if _, err := newTransfer(transferRequest{}).stat(target); errors.Is(err, errNotFound) {
			if _, err := createDir(parentID(target), nameOf(target)); err != nil {
				return nil, err
			}
			g.app.changed(parentID(target))
		} else if err != nil {
			return nil, err
		}
	}
	g.worker.paused(func() {
		g.app.state.change(func(s *stateData) {
			s.Google = googleState{Active: true, Source: source, Target: target, Albums: albums}
		})
		g.mutex.Lock()
		g.status, g.held = googleStatus{Running: true, Preparing: true}, time.Time{}
		g.mutex.Unlock()
	})
	g.app.arrange()
	return g.getStatus(), nil
}

// Forget about it. What was already copied stays there.
func (g *google) end() any {
	g.worker.paused(func() {
		g.app.state.change(func(s *stateData) { s.Google = googleState{} })
		g.mutex.Lock()
		g.status = googleStatus{}
		g.mutex.Unlock()
	})
	g.app.arrange()
	return g.getStatus()
}

func (g *google) request() {
	g.mutex.Lock()
	g.held = time.Time{}
	g.mutex.Unlock()
	g.worker.request()
}

func (g *google) cancel() {
	g.mutex.Lock()
	g.held = time.Now().Add(backupPause)
	g.mutex.Unlock()
	g.worker.stop()
}

func (g *google) moved(from string, to string) {
	state := g.app.state.get().Google
	if !state.Active || !isAt(state.Source, from) && !isAt(state.Target, from) {
		return
	}
	g.worker.paused(func() {
		g.app.state.change(func(s *stateData) {
			s.Google.Source = renamedID(s.Google.Source, from, to)
			s.Google.Target = renamedID(s.Google.Target, from, to)
		})
	})
}

func (g *google) getStatus() *googleStatus {
	g.mutex.Lock()
	defer g.mutex.Unlock()
	status := g.status
	status.googleState = g.app.state.get().Google
	if status.Bad == nil {
		status.Bad = []string{}
	}
	status.Failures = append([]transferFailure{}, status.Failures...)
	return &status
}

func (g *google) setStatus(change func(*googleStatus)) {
	g.mutex.Lock()
	wasRunning := g.status.Running
	change(&g.status)
	inform := g.status.Running != wasRunning || !g.status.Running || time.Since(g.informed) > 500*time.Millisecond
	if inform {
		g.informed = time.Now()
	}
	g.mutex.Unlock()
	if inform {
		g.app.emit("google", g.getStatus())
	}
}

// Copying.

type googleRun struct {
	g     *google
	state googleState
	rb    *rcbridge.RbTransfer
	zone  *time.Location
	t     *takeout

	mutex    sync.Mutex
	failures []transferFailure
	// Where every photo is now.
	copied map[string]albumPhoto
	count  int
	bad    []string
	// Failures in a row.
	failed atomic.Int64
}

type googleJob struct {
	file takeoutFile
	// A temporary file.
	path   string
	target string
	item   Item
	taken  int64
}

func (r *googleRun) fail(name string, err error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	message := friendly(err)
	if !slices.ContainsFunc(r.failures, func(f transferFailure) bool { return f.Message == message }) {
		r.failures = append(r.failures, transferFailure{name, message})
	}
}

func (g *google) run(ctx context.Context) bool {
	state := g.app.state.get().Google
	if !state.Active {
		return true
	}
	obstacle := func() string {
		g.mutex.Lock()
		held := time.Now().Before(g.held)
		g.mutex.Unlock()
		if held {
			return "paused"
		} else if !g.app.isUnmetered() {
			return "wifi"
		}
		return ""
	}
	if waiting := obstacle(); waiting != "" {
		g.setStatus(func(s *googleStatus) {
			*s = googleStatus{Waiting: waiting, Done: s.Done, Todo: s.Todo, Bytes: s.Bytes, Total: s.Total}
		})
		return false
	}

	outer := ctx
	ctx, cancel := g.app.whileUnmetered(ctx)
	defer cancel()
	g.app.host.Working("import", true)
	defer g.app.host.Working("import", false)
	defer os.RemoveAll(g.temp)
	g.setStatus(func(s *googleStatus) { *s = googleStatus{Running: true, Preparing: true} })

	r := &googleRun{g: g, state: state, rb: rcbridge.RbNewTransfer(), zone: g.app.zone(),
		failures: []transferFailure{}, copied: map[string]albumPhoto{}}
	defer r.rb.Cancel()
	defer context.AfterFunc(ctx, r.rb.Cancel)()
	err := r.copyAll(ctx)
	if err != nil && ctx.Err() == nil {
		r.fail("", err)
	}
	g.app.dates.store()

	waiting := ""
	if ctx.Err() != nil {
		waiting = obstacle()
	}
	isDone := ctx.Err() == nil && len(r.failures) == 0
	g.app.state.change(func(s *stateData) {
		if s.Google.Target != state.Target || !s.Google.Active {
			return
		}
		s.Google.Copied += r.count
		if isDone {
			s.Google.Active = false
			s.Google.Finished = time.Now().UnixMilli()
			s.Google.Damaged = len(r.bad)
			s.Google.Bad = r.bad[:min(len(r.bad), takeoutMaxBad)]
			s.Google.Known = max(0, len(r.t.files)-s.Google.Copied-len(r.bad))
		}
	})
	if r.count > 0 {
		g.app.changed(state.Target)
	}
	g.setStatus(func(s *googleStatus) {
		*s = googleStatus{Waiting: waiting, Done: s.Done, Todo: s.Todo, Bytes: s.Bytes, Total: s.Total, Failures: r.failures}
	})
	if isDone {
		g.app.arrange()
	}
	return isDone && outer.Err() == nil
}

func (r *googleRun) copyAll(ctx context.Context) error {
	g := r.g
	t, err := g.app.openTakeout(ctx, r.state.Source)
	if err != nil {
		return err
	}
	r.t = t
	defer t.close()
	for _, failure := range t.failures {
		r.fail(failure.Name, clearError(failure.Message))
	}
	months, err := g.app.openMonths(ctx, r.state.Target)
	if err != nil {
		return err
	}
	defer months.close()

	// The photos of the phone may already be there.
	places := []string{r.state.Target}
	if other := g.app.state.get().Backup.Target; other != "" && !isAt(other, r.state.Target) && !isAt(r.state.Target, other) {
		// It may have been deleted.
		if _, err := until(ctx, func() ([]Item, error) { return list(other) }); err == nil {
			places = append(places, other)
		}
	} else if other != "" {
		places[0] = other
	}
	existing, complete := g.app.allFiles(ctx, places, nil)
	if ctx.Err() != nil {
		return ctx.Err()
	} else if !complete {
		return clearError("Le contenu du dossier choisi n'a pas pu être lu. MesDrives réessaiera.")
	}
	there := map[string][]Item{}
	for _, item := range existing {
		key := googleKey(item.Name, item.Size)
		there[key] = append(there[key], item)
	}
	same := map[string]int{}
	for i := range t.files {
		file := &t.files[i]
		numbered := false
		if file.details, numbered = t.findDetails(file.folder, file.name); numbered {
			file.name, _ = splitNumber(file.name)
		}
		same[googleKey(file.name, file.size())]++
	}

	var todo []takeoutFile
	total := int64(0)
	for _, file := range t.files {
		key := googleKey(file.name, file.size())
		certain := same[key] == 1 && isSpecificName(file.name) && compressedTypes[extension(file.name)]
		found := -1
		for i, item := range there[key] {
			isSame, err := certain, error(nil)
			if !certain {
				isSame, err = rcbridge.RbDocIsCopy(ctx, item.ID, item.Size, item.Size, file.file.Open)
			}
			if err != nil && !isNotFound(err) && !isDamaged(err, file.local) {
				return err
			}
			if isSame {
				found = i
				break
			}
		}
		if found >= 0 {
			item := there[key][found]
			r.copied[file.key] = albumPhoto{item.ID, item.Name, item.Size, item.Modified}
			continue
		}
		todo = append(todo, file)
		total += file.size()
	}
	g.setStatus(func(s *googleStatus) { *s = googleStatus{Running: true, Todo: len(todo), Total: total} })

	next := make(chan googleJob)
	var group sync.WaitGroup
	for range takeoutLoaders {
		group.Go(func() {
			for job := range next {
				r.upload(ctx, job)
			}
		})
	}
	// Reading in order is much faster, so only the uploads happen at the same time.
	for _, file := range todo {
		if ctx.Err() != nil || r.failed.Load() >= takeoutMaxFailures {
			break
		}
		job, err := r.extract(ctx, file)
		if err == nil {
			if job.target, err = months.prepare(ctx, job.item, true); err == nil {
				next <- job
				continue
			}
			os.Remove(job.path)
		}
		switch {
		case ctx.Err() != nil:
		case isDamaged(err, file.local):
			r.mutex.Lock()
			r.bad = append(r.bad, file.name)
			r.mutex.Unlock()
			r.advance(file)
		default:
			r.failed.Add(1)
			r.fail(file.name, err)
		}
	}
	close(next)
	group.Wait()
	if ctx.Err() == nil && len(r.failures) == 0 && r.state.Albums {
		r.createAlbums()
	}
	return nil
}

func googleKey(name string, size int64) string { return fmt.Sprintf("%d/%s", size, originalName(name)) }

func isDamaged(err error, local bool) bool {
	var corrupt flate.CorruptInputError
	return errors.Is(err, zip.ErrChecksum) || errors.Is(err, zip.ErrFormat) || errors.Is(err, zip.ErrAlgorithm) ||
		errors.As(err, &corrupt) || local && errors.Is(err, io.ErrUnexpectedEOF)
}

func (r *googleRun) advance(file takeoutFile) {
	r.g.setStatus(func(s *googleStatus) {
		s.Done++
		s.Bytes += file.size()
	})
}

// The date needs more than one look at a photo, so it is stored for a moment. The
// folder is private.
func (r *googleRun) extract(ctx context.Context, file takeoutFile) (job googleJob, err error) {
	g := r.g
	if err := os.MkdirAll(g.temp, 0o700); err != nil {
		return job, err
	}
	if free := freeSpace(g.temp); free >= 0 && file.size() > free-offlineSpace {
		return job, clearError("Il n'y a pas assez de place sur cet appareil pour préparer ce fichier. Libérez de la place.")
	}
	in, err := file.file.Open()
	if err != nil {
		return job, err
	}
	defer in.Close()
	path := filepath.Join(g.temp, randomID()+"."+extension(file.name))
	out, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return job, err
	}
	defer func() {
		out.Close()
		if err != nil {
			os.Remove(path)
		}
	}()
	if _, err := io.Copy(out, contextReader{ctx, in}); err != nil {
		return job, err
	}

	taken, _ := takenFromFile(out, r.zone)
	modified := taken
	if modified == 0 {
		if file.details != nil {
			date, err := readDetails(file.details)
			if err != nil && !isDamaged(err, file.local) {
				return job, err
			}
			if !date.IsZero() {
				modified = date.UnixMilli()
			}
		}
	}
	if modified == 0 {
		modified = takenFromName(file.name, 0, r.zone)
	}
	if modified == 0 {
		modified = file.file.Modified.UnixMilli()
	}
	return googleJob{file: file, path: path, taken: taken,
		item: Item{Name: file.name, Size: file.size(), Modified: modified}}, nil
}

type contextReader struct {
	ctx context.Context
	in  io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.in.Read(p)
}

func (r *googleRun) upload(ctx context.Context, job googleJob) {
	defer os.Remove(job.path)
	in, err := os.Open(job.path)
	if err == nil {
		err = r.rb.UploadFrom(in, job.target, job.item.Modified)
		in.Close()
	}
	if err != nil {
		r.g.app.reserved.set(job.target, false)
		if ctx.Err() == nil {
			r.failed.Add(1)
			r.fail(job.file.name, err)
		}
		return
	}
	r.failed.Store(0)
	item := job.item
	item.Name = nameOf(job.target)
	r.g.app.dates.remember(item, job.taken)
	r.g.app.thumbs.addFrom(ctx, filepath.ToSlash(job.path), item)
	r.mutex.Lock()
	r.count++
	r.copied[job.file.key] = albumPhoto{job.target, item.Name, item.Size, item.Modified}
	r.mutex.Unlock()
	r.advance(job.file)
}

func (r *googleRun) createAlbums() {
	for name, keys := range r.t.albums {
		var photos []albumPhoto
		for _, key := range keys {
			if photo, ok := r.copied[key]; ok {
				photos = append(photos, photo)
			}
		}
		if len(photos) == 0 {
			continue
		}
		index := slices.IndexFunc(r.g.app.albums(), func(other album) bool { return strings.EqualFold(other.Name, name) })
		if index >= 0 {
			r.g.app.updateAlbum(r.g.app.albums()[index].ID, photos, nil)
		} else {
			r.g.app.createAlbum(name, photos)
		}
	}
}
