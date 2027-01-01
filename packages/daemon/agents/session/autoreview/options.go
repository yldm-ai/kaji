//go:build !js

package autoreview

import "strings"

// takes says what follows an option.
type takes byte

const (
	unknownOption takes = iota
	// nothing: the option stands alone.
	nothing
	// attached: a value may follow in the same word, as in --color=never.
	attached
	// oneValue and twoValues: a value follows, in the same word or in the next ones.
	oneValue
	twoValues
)

// options lists the options of one command that neither write a file, run a program nor read the environment. Everything else that begins with a dash is not known, a shortened long option and one of a newer version included.
//
// Note: why this is a list of what may be there, see .agents/notes/implemented/bug-fix/2026-12-29-only-known-options-go-without-asking.md.
type options struct {
	// alone, withValue and withAttached are the letters that may stand together behind one dash, by what follows them.
	alone, withValue, withAttached string
	// digits allows a number behind one dash, as in head -20.
	digits bool
	// apart means that a letter's value is the next word, and that letters go on behind it.
	apart bool
	// long are the options with a name. The name can hold a value ("cov-report=term"), which allows only that one.
	long map[string]takes
	// single means that long names are written with one dash, by find and by go, which takes two as well. There are no letters then.
	single bool
	// negated allows every --no- form.
	negated bool
	// exact means that the values are known for every version of the command. One may then begin with a dash; elsewhere that can also be an option in another version.
	exact bool
	// ends means that "--" ends the options, and that what follows may begin with a dash.
	ends bool
	// stop is an option after which everything belongs to a program of the workspace.
	stop string
}

// parsed is what options.parse found out about the words after a command.
type parsed struct {
	// operands counts the words that are no options and no values, and first is where the first of them stands, or -1.
	operands, first int
	// stopIdx is where o.stop appeared as an option (not a flag value), or len(args) if it did not.
	stopIdx int
	// known reports that every option is in the list.
	known bool
}

func (o *options) parse(args []string) parsed {
	p := parsed{first: -1, stopIdx: len(args)}
	operand := func(i int) {
		if p.operands++; p.first < 0 {
			p.first = i
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if len(a) < 2 || a[0] != '-' {
			operand(i)
			continue
		}
		if a == "--" {
			if !o.ends {
				continue
			}
			for i++; i < len(args); i++ {
				operand(i)
			}
			break
		}
		if o.stop != "" && a == o.stop {
			p.stopIdx = i
			break
		}
		values := 0
		switch o.find(a) {
		case unknownOption:
			return p
		case oneValue:
			values = 1
		case twoValues:
			values = 2
		}
		for ; values > 0 && i+1 < len(args); values-- {
			i++
			if v := args[i]; !o.exact && len(v) > 1 && v[0] == '-' {
				return p
			}
		}
	}
	p.known = true
	return p
}

// find returns what follows a, a word that begins with a dash.
func (o *options) find(a string) takes {
	name := a[1:]
	if strings.HasPrefix(name, "-") {
		name = name[1:]
	} else if !o.single {
		return o.letters(name)
	}
	if t := o.long[name]; t != unknownOption {
		return t
	}
	name, _, valued := strings.Cut(name, "=")
	if valued {
		if t := o.long[name]; t == attached || t == oneValue {
			return nothing
		}
		return unknownOption
	}
	if o.negated && strings.HasPrefix(name, "no-") {
		return nothing
	}
	return unknownOption
}

func (o *options) letters(s string) takes {
	needs := nothing
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case strings.IndexByte(o.alone, c) >= 0, o.digits && c >= '0' && c <= '9':
		case strings.IndexByte(o.withAttached, c) >= 0:
			return nothing
		case strings.IndexByte(o.withValue, c) >= 0:
			switch {
			case i+1 == len(s):
				return oneValue
			case !o.apart:
				return nothing
			}
			needs = oneValue
		default:
			return unknownOption
		}
	}
	return needs
}

// names builds a list of long options: "name" stands alone, "name[=]" may have a value in the same word, "name=" needs one and "name==" needs two.
func names(lists ...string) map[string]takes {
	out := map[string]takes{}
	for _, list := range lists {
		for _, n := range strings.Fields(list) {
			switch {
			case strings.HasSuffix(n, "[=]"):
				out[strings.TrimSuffix(n, "[=]")] = attached
			case strings.HasSuffix(n, "=="):
				out[strings.TrimSuffix(n, "==")] = twoValues
			case strings.HasSuffix(n, "="):
				out[strings.TrimSuffix(n, "=")] = oneValue
			default:
				out[n] = nothing
			}
		}
	}
	return out
}

// harmlessBins have no option that writes a file, runs a program of the caller's choice or reads the environment, neither in the GNU tools nor in those of macOS and the BSDs.
var harmlessBins = set("ls", "pwd", "echo", "cat", "head", "tail", "wc", "stat", "which", "type", "whoami", "uname", "basename", "dirname", "realpath", "readlink", "true", "false", "id", "du", "df",
	"diff", "cmp", "cut", "tr", "column", "nl", "tac", "md5", "md5sum", "sha1sum", "sha256sum", "shasum", "cksum")

// binOptions are the other programs that only read, with the options that keep them so.
var binOptions = map[string]*options{
	"grep":  &grepOptions,
	"egrep": &grepOptions,
	"fgrep": &grepOptions,
	"rg": {alone: "acFHhIiLlNnopqSsUuvwxzP0.V", withValue: "ABCEefgjMmdrtT", exact: true, ends: true, negated: true, long: names(
		"after-context= before-context= context= context-separator= auto-hybrid-regex binary block-buffered byte-offset case-sensitive color= colors= column count count-matches crlf debug dfa-size-limit= encoding= engine= field-context-separator= field-match-separator= file= files files-with-matches files-without-match fixed-strings follow glob= glob-case-insensitive heading hidden iglob= ignore-case ignore-file= ignore-file-case-insensitive include-zero invert-match json line-buffered line-number line-regexp max-columns= max-columns-preview max-count= max-depth= maxdepth= max-filesize= mmap multiline multiline-dotall null null-data one-file-system only-matching passthru passthrough path-separator= pcre2 pretty quiet regex-size-limit= regexp= replace= search-zip smart-case sort= sortr= stats stop-on-nonmatch text threads= trace trim type= type-add= type-clear= type-list type-not= unrestricted version vimgrep with-filename word-regexp")},
	"ag": {alone: "acDFfHhilLnQsStuUvwz0", withValue: "ABCGgmp", digits: true, long: names("after[=] before[=] context[=] count color nocolor column depth= files-with-matches files-without-matches filename nofilename follow group nogroup heading noheading hidden ignore= ignore-case ignore-dir= literal max-count= numbers nonumbers null only-matching path-to-ignore= print-long-lines search-binary silent smart-case case-sensitive stats unrestricted vimgrep invert-match word-regexp")},
	"find": {single: true, exact: true, long: names(
		"H L P E X d s x and or not a o true false follow daystart depth mount xdev noleaf ignore_readdir_race noignore_readdir_race warn nowarn print print0 ls prune quit empty executable readable writable nouser nogroup",
		"name= iname= path= ipath= wholename= iwholename= regex= iregex= regextype= lname= ilname= maxdepth= mindepth= type= xtype= size= mtime= ctime= atime= Btime= mmin= cmin= amin= Bmin= newer= anewer= cnewer= samefile= perm= user= group= uid= gid= links= inum= fstype= used= flags= printf=",
		newerForms)},
	"fd":   {alone: "0aFgHhiILlpqsuV1", withValue: "cdEejoSt", negated: true, long: names("absolute-path and= base-directory= case-sensitive changed-after= changed-before= changed-within= newer= older= color= exact-depth= exclude= extension= fixed-strings follow format= full-path glob hidden ignore-case ignore-file= list-details literal max-depth= maxdepth= max-results= min-depth= one-file-system owner= path-separator= print0 prune quiet regex relative-path search-path= show-errors size= strip-cwd-prefix[=] threads= type= unrestricted version")},
	"tree": {alone: "aACcdDFfghiJlNnpqQrSstUuvXx", withValue: "HILPT", digits: true, apart: true, long: names("charset= dirsfirst du device filelimit= filesfirst fromfile gitfile= gitignore ignore-case info infofile= inodes matchdirs metafirst noreport prune si sort[=] timefmt= version")},
	"file": {alone: "bdEhIikLlNnprSsvZz0", withValue: "eFP", long: names("brief dereference exclude= exclude-quiet= extension keep-going list mime mime-encoding mime-type no-buffer no-dereference no-pad no-sandbox parameter= preserve-date print0 raw separator= special-files uncompress uncompress-noreport version")},
	"date": {alone: "jnRu", withValue: "dfrvz", withAttached: "I", exact: true, long: names("date= debug file= iso-8601[=] reference= resolution rfc-3339= rfc-email universal utc version")},
	"sort": {alone: "bCcdfghiMmnRrsuVz", withValue: "kSt", long: names("batch-size= buffer-size= check[=] debug dictionary-order field-separator= files0-from= general-numeric-sort human-numeric-sort ignore-case ignore-leading-blanks ignore-nonprinting key= merge month-sort numeric-sort parallel= random-sort random-source= reverse sort= stable unique version version-sort zero-terminated")},
	"uniq": {alone: "cDdiuz", withValue: "fsw", long: names("all-repeated[=] check-chars= count group[=] ignore-case repeated skip-chars= skip-fields= unique version zero-terminated")},
	"jq":   {alone: "aCcehjMnrRsSV", long: names("arg== args argjson== ascii-output color-output compact-output exit-status indent= join-output jsonargs monochrome-output null-input raw-input raw-output raw-output0 rawfile== seq slurp slurpfile== sort-keys stream stream-errors tab unbuffered version")},
	// The program written in Go and the one in Python share the name.
	"yq":     {alone: "0CcejMNnPrV", withValue: "Iop", long: names("colors exit-status[=] expression= header-preprocess[=] indent= input-format= no-colors no-doc null-input nul-output output-format= prettyPrint string-interpolation[=] tojson unwrapScalar[=] version xml-attribute-prefix= xml-content-name= csv-separator= tsv-separator= yaml-fix-merge-anchor-to-spec yml-output raw-output compact-output slurp")},
	"base64": {alone: "dDh", withValue: "biw", long: names("break= decode ignore-garbage input= version wrap=")},
}

// newerForms are find's -newerXY.
var newerForms = func() string {
	var b strings.Builder
	for _, x := range "aBcm" {
		for _, y := range "aBcmt" {
			b.WriteString(" newer" + string(x) + string(y) + "=")
		}
	}
	return b.String()
}()

var grepOptions = options{alone: "abcEFGHhIiLlnoPqRrsUuVvwxyZz", withValue: "ABCDdefm", digits: true, exact: true, ends: true, long: names(
	"after-context= basic-regexp before-context= binary binary-files= byte-offset color[=] colour[=] context[=] count dereference-recursive devices= directories= exclude= exclude-dir= exclude-from= extended-regexp file= files-with-matches files-without-match fixed-strings group-separator= ignore-case no-ignore-case include= include-dir= initial-tab invert-match label= line-buffered line-number line-regexp max-count= no-filename no-group-separator no-messages null null-data only-matching perl-regexp quiet recursive regexp= silent text version with-filename word-regexp")}

// testOperators are the words of test that begin with a dash. -v is left out: Bash evaluates the subscript behind it.
var testOperators = set("-a", "-b", "-c", "-d", "-e", "-f", "-g", "-h", "-k", "-L", "-n", "-N", "-O", "-G", "-o", "-p", "-r", "-S", "-s", "-t", "-u", "-w", "-x", "-z", "-ef", "-nt", "-ot", "-eq", "-ne", "-lt", "-le", "-gt", "-ge")

// gitCommits are the options with which log, show, diff and their kin choose commits and draw them. The options differ from command to command, so the lists do as well: what stands alone in one takes a value in another.
var gitCommits = options{alone: "0123456789abcEeFgimPpqRrstuwWz", withValue: "GILnSU", withAttached: "BCMDX", negated: true, long: names(
	"abbrev[=] abbrev-commit after= all all-match ancestry-path[=] author= author-date-order before= binary boundary branches[=] break-rewrites[=] cached cc check cherry cherry-mark cherry-pick children clear-decorations color[=] color-moved[=] color-moved-ws= color-words[=] combined-all-paths committer= count cumulative date= date-order decorate[=] decorate-refs= decorate-refs-exclude= dense diff-algorithm= diff-filter= diff-merges= dirstat[=] dst-prefix= email encoding= exclude= exclude-first-parent-only exit-code expand-tabs[=] extended-regexp find-copies[=] find-copies-harder find-object= find-renames[=] first-parent fixed-strings follow format= full-diff full-history full-index function-context glob= graph grep= histogram ignore-all-space ignore-blank-lines ignore-cr-at-eol ignore-matching-lines= ignore-space-at-eol ignore-space-change ignore-submodules[=] indent-heuristic inter-hunk-context= invert-grep ita-invisible-in-index left-only left-right line-prefix= log-size max-count= max-parents= merge merge-base merges min-parents= minimal name-only name-status not notes[=] numbered numstat objects oneline parents patch patch-with-raw patch-with-stat patience perl-regexp pickaxe-all pickaxe-regex pretty[=] quiet raw reflog regexp-ignore-case relative[=] relative-date remotes[=] remerge-diff remove-empty right-only rotate-to= shortstat show-linear-break[=] show-notes[=] show-pulls simplify-by-decoration simplify-merges since= since-as-filter= skip= skip-to= source sparse src-prefix= staged stat[=] stat-count= stat-graph-width= stat-name-width= stat-width= submodule[=] summary tags[=] text timestamp topo-order unified= until= use-mailmap walk-reflogs word-diff[=] word-diff-regex= ws-error-highlight=")}

// gitOptions are the options of git's other commands that only read.
var gitOptions = map[string]*options{
	"diff": &gitCommits, "log": &gitCommits, "rev-list": &gitCommits, "shortlog": &gitCommits, "show": &gitCommits, "whatchanged": &gitCommits,
	"status":     {alone: "bsvz", withAttached: "Mu", negated: true, long: names("ahead-behind branch column[=] find-renames[=] ignore-submodules[=] ignored[=] long null porcelain[=] renames short show-stash untracked-files[=] verbose")},
	"rev-parse":  {alone: "q", long: names("abbrev-ref[=] absolute-git-dir all branches[=] default= disambiguate= end-of-options exclude= flags git-common-dir git-dir git-path= glob= is-bare-repository is-inside-git-dir is-inside-work-tree is-shallow-repository no-flags no-revs not path-format= quiet remotes[=] revs-only shared-index-path short[=] show-cdup show-object-format[=] show-prefix show-ref-format show-superproject-working-tree show-toplevel sq symbolic symbolic-full-name tags[=] verify")},
	"describe":   {long: names("abbrev[=] all always broken[=] candidates= contains debug dirty[=] exact-match exclude= first-parent long match= tags")},
	"blame":      {alone: "bceflnpstw", withValue: "LS", withAttached: "CM", negated: true, long: names("abbrev= color-by-age color-lines date= first-parent ignore-rev= ignore-revs-file= incremental line-porcelain minimal porcelain progress reverse root score-debug show-email show-name show-number show-stats since=")},
	"ls-files":   {alone: "cdfikmorstuvz", withValue: "xX", negated: true, long: names("abbrev[=] cached debug deduplicate deleted directory empty-directory eol error-unmatch exclude= exclude-from= exclude-per-directory= exclude-standard format= full-name ignored killed modified others recurse-submodules resolve-undo sparse stage unmerged with-tree=")},
	"ls-tree":    {alone: "dlrtz", long: names("abbrev[=] format= full-name full-tree long name-only name-status object-only")},
	"grep":       {alone: "aEFGHhIiLlnopPqrvwWz", withValue: "ABCefm", digits: true, negated: true, long: names("after-context= all-match and basic-regexp before-context= break cached color[=] column context= count exclude-standard extended-regexp files-with-matches files-without-match fixed-strings full-name function-context heading ignore-case invert-match line-number max-count= max-depth= name-only not null only-matching or perl-regexp quiet recurse-submodules recursive show-function text threads= untracked word-regexp")},
	"merge-base": {alone: "a", long: names("all fork-point independent is-ancestor octopus")},
	"show-ref":   {alone: "dqs", long: names("abbrev[=] branches dereference exists hash[=] head heads quiet tags verify")},
}

// goOptions are the options of the go commands in toolchainCommands together. Those in goOutputFlags write a file, which must stay in the workspace, and goPassedFlags checks what is handed on to the compiler and the linker.
var goOptions = options{single: true, exact: true, stop: "-args", long: names(
	"a all asan benchmem buildvcs[=] c changed cmd compiled cover deps diff e export failfast find fix fullpath i json[=] linkshared m modcacherw msan n race retracted[=] short src test trimpath v versions work x",
	"bench= benchtime= blockprofilerate= buildmode= count= covermode= coverpkg= cpu= f= fuzz= fuzzminimizetime= fuzztime= gcflags= installsuffix= ldflags= list= memprofilerate= mod= mutexprofilefraction= p= parallel= pgo= run= shuffle= skip= tags= timeout= vet=",
	"blockprofile= coverprofile= cpuprofile= memprofile= mutexprofile= o= outputdir= trace=")}

// goPassedFlags are the options that ldflags and gcflags may hand on. The compiler and the linker have others that write a file or run a program.
var goPassedFlags = map[string]map[string]bool{
	"ldflags": set("-s", "-w", "-X"),
	"gcflags": set("-N", "-l", "-m", "-m=2", "-S", "-e", "-B", "-dwarf=false"),
}

var gofmtOptions = options{single: true, long: names("d e l r= s w")}

// cargoOptions are the options of the cargo commands in toolchainCommands together, and cargoPassedOptions those behind "--", which go to another program.
var (
	cargoOptions = options{alone: "dhiqrv", withValue: "efFjp", long: names(
		"all all-features all-targets allow-dirty allow-no-vcs allow-staged bench= benches bin= bins charset= check color= depth= doc duplicates edges= example= examples exclude= features= filter-platform= fix format= format-version= frozen future-incompat-report ignore-rust-version invert[=] jobs= keep-going lib locked message-format= no-default-features no-dedupe no-deps no-fail-fast no-run offline package= prefix= profile= prune= quiet release target= test= tests timings[=] verbose workspace")}
	cargoPassedOptions = map[string]*options{
		"test":   {alone: "q", long: names("bench color= exact format= ignored include-ignored list no-capture nocapture quiet report-time show-output shuffle shuffle-seed= skip= test test-threads=")},
		"clippy": {withValue: "ADFW"},
		"fmt":    {alone: "lqv", long: names("check color= edition= files-with-diff quiet verbose")},
	}
)

var pytestOptions = options{alone: "hlqsvxV", withValue: "kmnW", withAttached: "r", long: names(
	"asyncio-mode= capture= co collect-only color= cov[=] cov-append cov-branch cov-fail-under= cov-report=term cov-report=term-missing cov-report=term-missing:skip-covered cov-report=xml cov-report=html deselect= disable-pytest-warnings disable-warnings dist= doctest-modules durations= durations-min= exitfirst failed-first ff fixtures fixtures-per-test full-trace ignore= ignore-glob= import-mode= last-failed last-failed-no-failures= lf markers maxfail= new-first nf no-cov no-header no-showlocals no-summary numprocesses= pyargs quiet reruns= runxfail setup-only setup-plan setup-show show-capture= showlocals stepwise stepwise-skip strict-config strict-markers sw tb= timeout= verbose verbosity= version xfail-tb")}

// writeOptions are the options of the commands that create, copy, move or delete files, whose operands are all checked. An option that names a target of its own is not among them.
var writeOptions = map[string]*options{
	"cp":    {alone: "acdfHiLlnPpRrsuvXx", long: names("archive debug dereference force interactive link no-clobber no-dereference no-target-directory one-file-system preserve[=] recursive reflink[=] sparse= strip-trailing-slashes symbolic-link update[=] verbose")},
	"mv":    {alone: "fhinTuv", long: names("debug force interactive no-clobber no-target-directory strip-trailing-slashes update[=] verbose")},
	"rm":    {alone: "dfIiPRrvWx", long: names("dir force interactive[=] one-file-system recursive verbose")},
	"rmdir": {alone: "pv", long: names("ignore-fail-on-non-empty parents verbose")},
	"mkdir": {alone: "pv", withValue: "m", long: names("mode= parents verbose")},
	"touch": {alone: "acfhm", withValue: "Adrt", long: names("date= no-create no-dereference reference= time=")},
}
