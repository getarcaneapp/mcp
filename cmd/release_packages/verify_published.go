// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json/v2"
	"flag"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/cmd/internal/releaseassets"
	"github.com/jmrplens/arcane-mcp/v3/internal/releasetargets"
)

// verify-published reads a release back from every place that serves it, as a
// user would, and holds what it gets to the release's signed checksums.txt.
// release.yml runs it after every channel has published, in a job that can
// write nothing. The signature of checksums.txt is checked before that, by the
// workflow, and so is the image, whose binary is built apart from these.
//
//   - The GitHub release: each asset checksums.txt names; with --mcpb-dir each
//     .mcpb bundle, which checksums.txt cannot name, against the build's own;
//     and the provenance asset, which has to name those files and no other.
//   - npm: the launcher, which has to pin the six platform packages to this
//     version, and in each of those the binary and the notices.
//   - PyPI: the six wheels and no other file, the binary and the notices in
//     each, and the statement PyPI keeps about who uploaded it.
//   - NuGet: the pointer has to list the version; the notices in all seven
//     packages, and the binary in the six runtime packages.
//
// The jobs that built the packages hand on the digests of the files they
// validated. With them each file is compared as a whole: a tarball with an
// added install script has the right binary and is refused all the same. The
// signature nuget.org adds to a package is taken off first.

// The names of the packages where they are served.
const (
	publishedLauncher = "@jmrp.io/" + commandName // on npm
	publishedWheel    = "jmrplens_arcane_mcp"     // packageName, as a wheel's file name has it
)

// verifyOptions is the command line of verify-published.
type verifyOptions struct {
	version, checksums string
	// The addresses of the services, without a slash at the end. integrity is
	// "" when nothing serves the statements of PyPI.
	release, npm, pypi, integrity, nuget string
	// The digests handed on by the jobs that built each channel's packages, and
	// the directory of the bundles: paths, or "" for none.
	tarballs, wheels, packages, bundles string
	skip                                map[string]*bool
	retryBudget, nugetDeadline, hard    time.Duration // from the start of the run
	retryDelay                          time.Duration
}

// channels are what verify-published reads, in order.
var channels = []struct {
	name  string
	check func(v *verifier, ctx context.Context)
}{
	{"release", (*verifier).checkRelease},
	{"npm", (*verifier).checkNPM},
	{"pypi", (*verifier).checkPyPI},
	{"nuget", (*verifier).checkNuGet},
}

// runVerifyPublished is the subcommand verify-published.
func runVerifyPublished(ctx context.Context, c *call, args []string) error {
	o, err := c.readVerifyOptions(args)
	if err != nil {
		return err
	}
	return c.verifyPublished(ctx, o, http.DefaultTransport)
}

// readVerifyOptions reads the command line.
func (c *call) readVerifyOptions(args []string) (verifyOptions, error) {
	o := verifyOptions{skip: map[string]*bool{}}
	set := newFlags()
	set.StringVar(&o.release, "release-url", "", "where the assets of the release are (default: the release on GitHub)")
	set.StringVar(&o.npm, "npm-url", "https://registry.npmjs.org", "the npm registry")
	set.StringVar(&o.pypi, "pypi-url", "https://pypi.org/pypi", "the JSON API of PyPI")
	set.StringVar(&o.integrity, "pypi-integrity-url", "",
		"the integrity API of PyPI (default: PyPI's own; with another --pypi-url none, and the statements about the wheels are not checked)")
	set.StringVar(&o.nuget, "nuget-url", "https://api.nuget.org/v3-flatcontainer", "the flat container of NuGet")
	set.StringVar(&o.tarballs, "npm-sha256", "", "`file` with the digests of the tarballs publish-npm validated")
	set.StringVar(&o.wheels, "wheels-sha256", "", "`file` with the digests of the wheels publish-pypi validated")
	set.StringVar(&o.packages, "packages-sha256", "", "`file` with the digests of the packages publish-nuget validated")
	set.StringVar(&o.bundles, "mcpb-dir", "", "`directory` with the .mcpb bundles of the build, to compare with the release's")
	for _, channel := range channels {
		o.skip[channel.name] = set.Bool("skip-"+channel.name, false, "do not check "+channel.name)
	}
	secondsVar(set, &o.retryBudget, "retry-budget", 900, "until when GitHub, npm and PyPI may be tried again, from the start (0: nothing is tried again)")
	secondsVar(set, &o.retryDelay, "retry-delay", 20, "the pause between two attempts")
	secondsVar(set, &o.nugetDeadline, "nuget-deadline", 2400, "until when NuGet may be waited for, from the start")
	secondsVar(set, &o.hard, "hard-deadline", 2700, "when the run ends, whatever is not done, from the start")
	positional, err := parse(set, args, 2)
	if err != nil {
		return verifyOptions{}, err
	}
	o.version = positional[0]
	if !releaseVersion.MatchString(o.version) {
		return verifyOptions{}, usageError{fmt.Errorf("the version must be X.Y.Z, got %q", o.version)}
	}
	if o.checksums, err = c.path(positional[1]); err != nil {
		return verifyOptions{}, err
	}
	for _, path := range []*string{&o.tarballs, &o.wheels, &o.packages, &o.bundles} {
		if *path, err = c.optionalPath(*path); err != nil {
			return verifyOptions{}, err
		}
	}
	if o.retryBudget == 0 { // a run days later, which waits for nothing
		o.nugetDeadline = 0
	}
	if o.release == "" {
		o.release = repositoryURL + "/releases/download/v" + o.version
	}
	if o.integrity == "" && isPyPI(o.pypi) {
		o.integrity = "https://pypi.org/integrity"
	}
	for _, address := range []*string{&o.release, &o.npm, &o.pypi, &o.integrity, &o.nuget} {
		*address = strings.TrimRight(*address, "/")
	}
	return o, nil
}

// isPyPI says whether an address is on PyPI itself, which has the statements
// about the wheels, and not on another index or a stand-in.
func isPyPI(address string) bool {
	parsed, err := url.Parse(address)
	return err == nil && strings.EqualFold(parsed.Hostname(), "pypi.org")
}

// longestWait is the most seconds an option takes: a day, far more than the
// job that runs this may last.
const longestWait = 24 * 60 * 60

// secondsVar adds an option that is a number of seconds.
func secondsVar(set *flag.FlagSet, value *time.Duration, name string, initial int, usage string) {
	*value = time.Duration(initial) * time.Second
	set.Func(name, fmt.Sprintf("%s, in `seconds` (default %d)", usage, initial), func(text string) error {
		number, err := strconv.ParseFloat(text, 64)
		if err == nil && number >= 0 && number <= longestWait {
			*value = time.Duration(number * float64(time.Second))
			return nil
		}
		return fmt.Errorf("want seconds, from 0 to %d", longestWait)
	})
}

// verifier is one run of verify-published.
type verifier struct {
	*call
	verifyOptions
	client   *http.Client
	largest  int64      // the most bytes of one answer, and of one archive unpacked
	retry    *allowance // of GitHub, npm and PyPI
	listing  *allowance // of NuGet, which validates each package before it lists it
	assets   releaseassets.Checksums
	handed   map[string]handoff // by channel
	problems problems
	checks   int // that found nothing wrong
}

// handoff are the digests of the files a job validated, by name.
type handoff struct {
	job     string
	digests map[string]string // nil when the run was given none
}

// verifyPublished checks every channel, over transport.
func (c *call) verifyPublished(ctx context.Context, o verifyOptions, transport http.RoundTripper) error {
	start := time.Now()
	v := &verifier{
		call: c, verifyOptions: o, client: &http.Client{Transport: transport}, largest: largestDownload,
		retry:   &allowance{until: start.Add(o.retryBudget), pause: o.retryDelay},
		listing: &allowance{until: start.Add(o.nugetDeadline), pause: o.retryDelay},
	}
	if err := v.readDigests(); err != nil {
		return err
	}
	end := start.Add(o.hard)
	ctx, cancel := context.WithDeadlineCause(ctx, end, errHardDeadline)
	defer cancel()
	v.printf("Verifying arcane-mcp %s against the %d entries of %s\n", o.version, len(v.assets.Names), o.checksums)
	for _, channel := range channels {
		if *o.skip[channel.name] {
			v.printf("  ..  %s: skipped\n", channel.name)
			continue
		}
		channel.check(v, ctx)
	}
	if len(v.problems) == 0 {
		v.printf("\n%d checks passed; every channel serves what the release signed.\n", v.checks)
		return nil
	}
	v.printf("\nFAILED (%d). Waits: %d for GitHub, npm and PyPI; %d for NuGet (%ds were left before the hard deadline). "+
		"A download that never came back is a version not served yet or never published; "+
		"a digest that differs is a wrong file, and waiting cannot fix it.\n",
		len(v.problems), v.retry.waits, v.listing.waits, int(max(0, time.Until(end)).Seconds()))
	return v.problems
}

// readDigests reads checksums.txt, which has to name the six binaries and the
// notices, and the digests of the validated packages.
func (v *verifier) readDigests() error {
	var err error
	if v.assets, err = releaseassets.ReadChecksums(v.checksums); err != nil {
		return err
	}
	names := []string{noticesName}
	for _, target := range releasetargets.All() {
		names = append(names, target.Asset)
	}
	names = slices.DeleteFunc(names, func(name string) bool { return v.assets.Digests[name] != "" })
	if len(names) != 0 {
		return fmt.Errorf("%s lacks %q", v.checksums, names)
	}
	v.handed = map[string]handoff{}
	for _, from := range []struct{ channel, job, path string }{
		{"npm", "publish-npm", v.tarballs}, {"pypi", "publish-pypi", v.wheels}, {"nuget", "publish-nuget", v.packages},
	} {
		h := handoff{job: from.job}
		if from.path != "" {
			sums, readErr := releaseassets.ReadChecksums(from.path)
			if readErr != nil {
				return readErr
			}
			h.digests = sums.Digests
		}
		v.handed[from.channel] = h
	}
	return nil
}

// problemf notes something wrong.
func (v *verifier) problemf(format string, args ...any) {
	v.problems = append(v.problems, fmt.Sprintf(format, args...))
}

// okf notes a check that found nothing wrong.
func (v *verifier) okf(label, format string, args ...any) {
	v.checks++
	v.printf("  ok  %-37s %s\n", label, fmt.Sprintf(format, args...))
}

// download is fetch, with a failure noted under label. It says whether it has
// the data. A registry may leave out the address of a file, which no attempt
// can change.
func (v *verifier) download(ctx context.Context, label, address string, retry *allowance) ([]byte, bool) {
	if address == "" {
		v.problemf("%s: the registry gives no address for the file", label)
		return nil, false
	}
	data, err := v.fetch(ctx, address, retry)
	if err != nil {
		v.problemf("%s: %v", label, err)
		return nil, false
	}
	return data, true
}

// downloadJSON is download for a document, read into value.
func (v *verifier) downloadJSON(ctx context.Context, label, address string, retry *allowance, value any) bool {
	data, ok := v.download(ctx, label, address, retry)
	if !ok {
		return false
	}
	if err := json.Unmarshal(data, value); err != nil {
		v.problemf("%s: %s is not the JSON it should be: %v", label, address, err)
		return false
	}
	return true
}

// compare holds data, found at where, to the digest checksums.txt has for an
// asset.
func (v *verifier) compare(label string, data []byte, asset, where string) {
	if got, want := releaseassets.Digest(data), v.assets.Digests[asset]; got != want {
		v.problemf("%s: %s has sha256 %s, but the signed checksums.txt says %s is %s", label, where, got, asset, want)
		return
	}
	v.okf(label, "%s", asset)
}

// carried is a file of the release inside a package.
type carried struct{ path, asset string }

// checkContents unpacks a package and holds the files of the release in it to
// checksums.txt. Another file with the command's name is refused wherever it
// is: an installer or a shell could take it for the command.
func (v *verifier) checkContents(label, address string, data []byte, unpack unpacker, want ...carried) {
	files, err := unpack(data, v.largest)
	if err != nil {
		v.problemf("%s: %s cannot be unpacked: %v", label, address, err)
		return
	}
	for _, w := range want {
		content, found := files[w.path]
		if !found {
			v.problemf("%s: %s carries no %s", label, address, w.path)
			continue
		}
		v.compare(label, content, w.asset, address)
		delete(files, w.path)
	}
	for _, path := range slices.Sorted(maps.Keys(files)) {
		if named := path[strings.LastIndexAny(path, `/\`)+1:]; strings.TrimSuffix(strings.ToLower(named), ".exe") == commandName {
			v.problemf("%s: %s has %s, which is not the command's place", label, address, path)
		}
	}
}

// expectHanded says when a channel's files cannot be compared as a whole, and
// notes what the job validated that is none of the files the channel should
// serve.
func (v *verifier) expectHanded(channel string, files []string) {
	h := v.handed[channel]
	if h.digests == nil {
		v.printf("  ..  %s: no digests of %s were given, so the files are not compared as a whole\n", channel, h.job)
		return
	}
	for _, name := range slices.Sorted(maps.Keys(h.digests)) {
		if !slices.Contains(files, name) {
			v.problemf("%s: %s validated %s, which is not one of the files of %s", channel, h.job, name, v.version)
		}
	}
}

// checkHanded holds a whole file to the digest the channel's job handed on.
func (v *verifier) checkHanded(channel, label, name string, data []byte) {
	h := v.handed[channel]
	if h.digests == nil {
		return
	}
	if got, want := releaseassets.Digest(data), h.digests[name]; got != want {
		v.problemf("%s: %s is sha256 %s, %s validated %q", label, name, got, h.job, want)
		return
	}
	v.okf(label, "%s is the file %s validated", name, h.job)
}

// --- The GitHub release ---

// checkRelease checks the assets, the bundles and the provenance.
func (v *verifier) checkRelease(ctx context.Context) {
	shipped := make([]provenanceSubject, 0, len(v.assets.Names))
	for _, name := range v.assets.Names {
		shipped = append(shipped, provenanceSubject{name, v.assets.Digests[name]})
		address := v.release + "/" + name
		if data, ok := v.download(ctx, "release "+name, address, v.retry); ok {
			v.compare("release", data, name, address)
		}
	}
	if v.bundles != "" {
		shipped = append(shipped, v.checkBundles(ctx)...)
	}
	v.checkProvenance(ctx, shipped)
}

// bundleSuffix ends the names of the Claude Desktop extensions.
const bundleSuffix = ".mcpb"

// checkBundles holds each bundle the release serves to the build's, and
// returns the build's.
func (v *verifier) checkBundles(ctx context.Context) []provenanceSubject {
	files, err := os.ReadDir(v.bundles)
	if err != nil {
		v.problemf("release: the bundles cannot be listed: %v", err)
		return nil
	}
	var built []provenanceSubject
	for _, file := range files {
		name := file.Name()
		if !strings.HasSuffix(name, bundleSuffix) {
			continue
		}
		label := "release " + name
		data, readErr := readFile(filepath.Join(v.bundles, name))
		if readErr != nil {
			v.problemf("%s: %v", label, readErr)
			continue
		}
		want := releaseassets.Digest(data)
		built = append(built, provenanceSubject{name, want})
		served, ok := v.download(ctx, label, v.release+"/"+url.PathEscape(name), v.retry)
		if !ok {
			continue
		}
		if got := releaseassets.Digest(served); got != want {
			v.problemf("%s: served sha256 %s, the build made %s", label, got, want)
			continue
		}
		v.okf("release", "%s (the build's bundle)", name)
	}
	return built
}

// checkProvenance wants the provenance asset to name the files the release
// ships, all of them and no other.
func (v *verifier) checkProvenance(ctx context.Context, shipped []provenanceSubject) {
	const label = "release " + provenanceName
	text, ok := v.download(ctx, label, v.release+"/"+provenanceName, v.retry)
	if !ok {
		return
	}
	named, err := provenanceSubjects(text)
	if err != nil {
		v.problemf("%s: %v", label, err)
		return
	}
	if v.bundles == "" { // nothing says what the bundles should be
		named = slices.DeleteFunc(named, func(s provenanceSubject) bool { return strings.HasSuffix(s.name, bundleSuffix) })
	}
	found := subjectProblems(named, shipped)
	for _, problem := range found {
		v.problemf("%s: %s", label, problem)
	}
	if len(found) == 0 {
		v.okf("release", "%s names the %d files with their digests", provenanceName, len(shipped))
	}
}

// --- npm ---

// checkNPM checks the launcher and the six platform packages.
func (v *verifier) checkNPM(ctx context.Context) {
	names, pins := []string{publishedLauncher}, map[string]string{}
	for _, target := range releasetargets.All() {
		name := publishedLauncher + "-" + target.NPM
		names, pins[name] = append(names, name), v.version
	}
	files := make([]string, 0, len(names))
	for _, name := range names {
		files = append(files, v.tarballName(name))
	}
	v.expectHanded("npm", files)

	launcher, _, ok := v.npmPackage(ctx, publishedLauncher)
	switch {
	case !ok: // it is noted already
	case !maps.Equal(launcher.OptionalDependencies, pins):
		v.problemf("npm %s: optionalDependencies %q, want the six platform packages at %s", publishedLauncher, launcher.OptionalDependencies, v.version)
	default:
		v.okf("npm "+publishedLauncher, "pins the six platform packages")
	}
	for _, target := range releasetargets.All() {
		label := publishedLauncher + "-" + target.NPM
		platform, tarball, served := v.npmPackage(ctx, label)
		if served {
			v.checkContents("npm "+target.NPM, platform.Dist.Tarball, tarball, unpackTar,
				carried{"package/" + target.Executable(commandName), target.Asset}, carried{"package/" + noticesName, noticesName})
		}
	}
}

// tarballName is the file npm pack makes of a package.
func (v *verifier) tarballName(name string) string {
	return strings.NewReplacer("@", "", "/", "-").Replace(name) + "-" + v.version + ".tgz"
}

// npmVersion is what the registry says about a version of a package.
type npmVersion struct {
	OptionalDependencies map[string]string `json:"optionalDependencies"`
	Dist                 struct {
		Tarball   string `json:"tarball"`
		Integrity string `json:"integrity"`
	} `json:"dist"`
}

// npmPackage downloads the tarball of a package, and holds it to the digest
// npm lists for it and to the one publish-npm handed on. It says whether there
// is one.
func (v *verifier) npmPackage(ctx context.Context, name string) (version npmVersion, tarball []byte, ok bool) {
	label := "npm " + name
	if !v.downloadJSON(ctx, label, v.npm+"/"+url.PathEscape(name)+"/"+v.version, v.retry, &version) {
		return version, nil, false
	}
	tarball, ok = v.download(ctx, label, version.Dist.Tarball, v.retry)
	if !ok {
		return version, nil, false
	}
	sum := sha512.Sum512(tarball)
	if got := "sha512-" + base64.StdEncoding.EncodeToString(sum[:]); got != version.Dist.Integrity {
		v.problemf("%s: %s is %s, npm lists %q", label, version.Dist.Tarball, got, version.Dist.Integrity)
	}
	v.checkHanded("npm", label, v.tarballName(name), tarball)
	return version, tarball, true
}

// --- PyPI ---

// pypiFile is what PyPI says about a file of a version.
type pypiFile struct {
	Filename string `json:"filename"`
	URL      string `json:"url"`
	Digests  struct {
		SHA256 string `json:"sha256"`
	} `json:"digests"`
}

// checkPyPI checks that PyPI has the six wheels and nothing else: pip would
// install a source archive where no wheel fits, and run what is in it.
func (v *verifier) checkPyPI(ctx context.Context) {
	wheels, names := map[string]releasetargets.Target{}, []string{}
	for _, target := range releasetargets.All() {
		name := fmt.Sprintf("%s-%s-py3-none-%s.whl", publishedWheel, v.version, target.WheelTag)
		names, wheels[name] = append(names, name), target
	}
	v.expectHanded("pypi", names)
	if v.integrity == "" {
		v.printf("  ..  pypi: no --pypi-integrity-url was given with --pypi-url, so who uploaded the wheels is not checked\n")
	}
	var served struct {
		URLs []pypiFile `json:"urls"`
	}
	if !v.downloadJSON(ctx, "pypi", v.pypi+"/"+packageName+"/"+v.version+"/json", v.retry, &served) {
		return
	}
	for _, file := range served.URLs {
		target, expected := wheels[file.Filename]
		if !expected {
			v.problemf("pypi %s: not one of the six wheels of %s", file.Filename, v.version)
			continue
		}
		delete(wheels, file.Filename)
		v.checkWheel(ctx, target, file)
	}
	for _, name := range names {
		if _, missing := wheels[name]; missing {
			v.problemf("pypi: no wheel %s", name)
		}
	}
}

// checkWheel checks one wheel.
func (v *verifier) checkWheel(ctx context.Context, target releasetargets.Target, file pypiFile) {
	label := "pypi " + target.RID
	data, ok := v.download(ctx, label, file.URL, v.retry)
	if !ok {
		return
	}
	folder := publishedWheel + "-" + v.version
	v.checkContents(label, file.Filename, data, unpackZip,
		carried{folder + ".data/scripts/" + target.Executable(commandName), target.Asset},
		carried{folder + ".dist-info/licenses/" + noticesName, noticesName})
	digest := releaseassets.Digest(data)
	if digest != file.Digests.SHA256 {
		v.problemf("%s: PyPI lists sha256 %q for %s, the downloaded file is %s", label, file.Digests.SHA256, file.Filename, digest)
	}
	v.checkHanded("pypi", label, file.Filename, data)
	if v.integrity == "" {
		return
	}
	address := v.integrity + "/" + packageName + "/" + v.version + "/" + file.Filename + "/provenance"
	provenance, ok := v.download(ctx, label, address, v.retry)
	if !ok {
		return
	}
	if err := checkAttested(provenance, provenanceSubject{file.Filename, digest}); err != nil {
		v.problemf("%s: %s: %v", label, file.Filename, err)
		return
	}
	v.okf(label, "%s was uploaded by %s", file.Filename, ourPublisher)
}

// --- NuGet ---

// checkNuGet checks the pointer and the six runtime packages, once the version
// is listed.
func (v *verifier) checkNuGet(ctx context.Context) {
	targets := releasetargets.All()
	files := []string{v.nugetFile(packageName)}
	for _, target := range targets {
		files = append(files, v.nugetFile(packageName+"."+target.RID))
	}
	v.expectHanded("nuget", files)
	if !v.nugetListed(ctx) {
		return
	}
	notices := carried{noticesName, noticesName}
	v.checkNuGetPackage(ctx, packageName, notices)
	for _, target := range targets {
		v.checkNuGetPackage(ctx, packageName+"."+target.RID,
			carried{"tools/any/" + target.RID + "/" + target.Executable(commandName), target.Asset}, notices)
	}
}

// nugetFile is the file name of a package.
func (v *verifier) nugetFile(id string) string { return id + "." + v.version + ".nupkg" }

// nugetListed waits until NuGet lists the version of the pointer: while it
// validates a package its index answers without it. It says whether it does.
func (v *verifier) nugetListed(ctx context.Context) bool {
	const label = "nuget " + packageName
	for attempt := 1; ; attempt++ {
		var index struct {
			Versions []string `json:"versions"`
		}
		if !v.downloadJSON(ctx, label, v.nuget+"/"+packageName+"/index.json", v.listing, &index) {
			return false
		}
		if slices.Contains(index.Versions, v.version) {
			v.okf(label, "lists %s", v.version)
			return true
		}
		if !v.listing.wait(ctx) {
			v.problemf("%s: %s is not listed (after %d attempt(s))", label, v.version, attempt)
			return false
		}
		v.printf("  .. %s: %s not listed yet; retrying (attempt %d)\n", label, v.version, attempt+1)
	}
}

// checkNuGetPackage checks one package.
func (v *verifier) checkNuGetPackage(ctx context.Context, id string, want ...carried) {
	label, file := "nuget "+id, v.nugetFile(id)
	address := v.nuget + "/" + id + "/" + v.version + "/" + file
	data, ok := v.download(ctx, label, address, v.listing)
	if !ok {
		return
	}
	plain, err := unsigned(data)
	if err != nil {
		v.problemf("%s: the repository signature cannot be removed: %v", label, err)
		return
	}
	v.checkContents(label, address, plain, unpackZip, want...)
	v.checkHanded("nuget", label, file, plain)
}
