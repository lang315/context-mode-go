package executor

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// scriptExt maps a language to its temp script extension (executor.ts:23-36).
var scriptExt = map[Language]string{
	JavaScript: "js", TypeScript: "ts", Python: "py", Shell: "sh", Ruby: "rb", Go: "go",
	Rust: "rs", PHP: "php", Perl: "pl", R: "R", Elixir: "exs", CSharp: "csx",
}

// jsonQuote mirrors JSON.stringify for a string (no HTML escaping).
func jsonQuote(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// shQuote single-quotes s for POSIX sh (executor.ts:63-65).
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// wrapJS wraps JS/TS in an async main so top-level await works, and counts
// the bytes the code reads through fs.readFileSync/readFile, fetch and
// http(s).get/request. The counts go to stderr at exit as __CM_FS__:<n> and
// __CM_NET__:<n> lines, which takeCounters removes. Port of server.ts:1756-1820.
func wrapJS(code string, background bool) string {
	s := jsCounters + code + "\n}\n__cm_main().catch(e=>{console.error(e);process.exitCode=1});"
	if background {
		s += "\nsetInterval(()=>{},2147483647);"
	}
	return s + "\n})(typeof require!=='undefined'?require:null);"
}

// jsCounters is the part of the server.ts:1761-1817 template before the code.
const jsCounters = `
// FS read instrumentation — count bytes read via fs.readFileSync/readFile
let __cm_fs=0;
process.on('exit',()=>{if(__cm_fs>0)try{process.stderr.write('__CM_FS__:'+__cm_fs+'\n')}catch{}});
(function(){
  try{
    var f=typeof require!=='undefined'?require('fs'):null;
    if(!f)return;
    var ors=f.readFileSync;
    f.readFileSync=function(){var r=ors.apply(this,arguments);if(Buffer.isBuffer(r))__cm_fs+=r.length;else if(typeof r==='string')__cm_fs+=Buffer.byteLength(r);return r;};
    var orf=f.readFile;
    if(orf)f.readFile=function(){var a=Array.from(arguments),cb=a.pop();orf.apply(this,a.concat([function(e,d){if(!e&&d){if(Buffer.isBuffer(d))__cm_fs+=d.length;else if(typeof d==='string')__cm_fs+=Buffer.byteLength(d);}cb(e,d);}]));};
  }catch{}
})();
let __cm_net=0;
// Report network bytes on process exit — works with both promise and callback patterns.
// process.on('exit') fires after all I/O completes, unlike .finally() which fires
// when __cm_main() resolves (immediately for callback-based http.get without await).
process.on('exit',()=>{if(__cm_net>0)try{process.stderr.write('__CM_NET__:'+__cm_net+'\n')}catch{}});
;(function(__cm_req){
// Intercept globalThis.fetch
const __cm_f=globalThis.fetch;
globalThis.fetch=async(...a)=>{const r=await __cm_f(...a);
try{const cl=r.clone();const b=await cl.arrayBuffer();__cm_net+=b.byteLength}catch{}
return r};
// Shadow CJS require with http/https network tracking.
const __cm_hc=new Map();
const __cm_hm=new Set(['http','https','node:http','node:https']);
function __cm_wf(m,origFn){return function(...a){
  const li=a.length-1;
  if(li>=0&&typeof a[li]==='function'){const oc=a[li];a[li]=function(res){
    res.on('data',function(c){__cm_net+=c.length});oc(res);};}
  const req=origFn.apply(m,a);
  const oOn=req.on.bind(req);
  req.on=function(ev,cb,...r){
    if(ev==='response'){return oOn(ev,function(res){
      res.on('data',function(c){__cm_net+=c.length});cb(res);
    },...r);}
    return oOn(ev,cb,...r);
  };
  return req;
}}
var require=__cm_req?function(id){
  const m=__cm_req(id);
  if(!__cm_hm.has(id))return m;
  const k=id.replace('node:','');
  if(__cm_hc.has(k))return __cm_hc.get(k);
  const w=Object.create(m);
  if(typeof m.get==='function')w.get=__cm_wf(m,m.get);
  if(typeof m.request==='function')w.request=__cm_wf(m,m.request);
  __cm_hc.set(k,w);return w;
}:__cm_req;
if(__cm_req){if(__cm_req.resolve)require.resolve=__cm_req.resolve;
if(__cm_req.cache)require.cache=__cm_req.cache;}
async function __cm_main(){
`

// counterLine matches a wrapJS counter line. It starts with a literal so a
// large stderr is scanned fast; takeCounters adds the newline before it.
var counterLine = regexp.MustCompile(`__CM_(?:FS|NET)__:(\d+)\n?`)

// takeCounters removes the counter lines from stderr, each with the newline
// before it as the server.ts:1830-1842 replace of \n?__CM_…\n? does, and
// returns their sum.
func takeCounters(stderr string) (string, int64) {
	ms := counterLine.FindAllStringSubmatchIndex(stderr, -1)
	if ms == nil {
		return stderr, 0
	}
	var out strings.Builder
	var n int64
	last := 0
	for _, m := range ms {
		v, _ := strconv.ParseInt(stderr[m[2]:m[3]], 10, 64)
		n += v
		start := m[0]
		if start > last && stderr[start-1] == '\n' {
			start--
		}
		out.WriteString(stderr[last:start])
		last = m[1]
	}
	out.WriteString(stderr[last:])
	return out.String(), n
}

// prepareCode applies every source transform before the script is written:
// the JS wrapper, then executor.ts:333-347 fixups.
func prepareCode(lang Language, code, projectDir string, background bool) string {
	if lang == JavaScript || lang == TypeScript {
		code = wrapJS(code, background)
	}
	switch lang {
	case Go:
		if !strings.Contains(code, "package ") {
			code = "package main\n\nimport \"fmt\"\n\nfunc main() {\n" + code + "\n}\n"
		}
	case PHP:
		if !strings.HasPrefix(strings.TrimLeftFunc(code, unicode.IsSpace), "<?") {
			code = "<?php\n" + code
		}
	case Elixir:
		if _, err := os.Stat(filepath.Join(projectDir, "mix.exs")); err == nil {
			q := jsonQuote(filepath.Join(projectDir, "_build/dev/lib"))
			code = "Path.wildcard(Path.join(" + q + ", \"*/ebin\"))\n|> Enum.each(&Code.prepend_path/1)\n\n" + code
		}
	}
	return code
}

// writeScript writes code to dir/script.<ext> and returns its path. Shell scripts are
// 0700 and restore the parent PATH on line 1 (executor.ts:67-75, 349-367).
func writeScript(dir string, lang Language, code, parentPATH string) (string, error) {
	fp := filepath.Join(dir, "script."+scriptExt[lang])
	mode := os.FileMode(0o644)
	if lang == Shell {
		mode = 0o700
		if parentPATH != "" {
			code = "export PATH=" + shQuote(parentPATH) + "\n" + code
		}
	}
	return fp, os.WriteFile(fp, []byte(code), mode)
}

// osTempDir is the real per-user temp dir, ignoring a TMPDIR override that may point
// into the project. Port of executor.ts:99-111 (POSIX).
var osTempDir = sync.OnceValue(detectOSTempDir)

func detectOSTempDir() string {
	if runtime.GOOS == "darwin" {
		cmd := exec.Command("getconf", "DARWIN_USER_TEMP_DIR")
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "TMPDIR=") {
				cmd.Env = append(cmd.Env, kv)
			}
		}
		out, err := cmd.Output()
		dir := strings.TrimSpace(string(out))
		if cwd, _ := os.Getwd(); err == nil && dir != "" && dir != cwd {
			return dir
		}
	}
	// linux: TS takes dirname(mktemp -u -d) with TMPDIR unset, which is /tmp.
	return "/tmp"
}
