package langs

import (
	"path"
	"regexp"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture"
)

// The Serverless Framework declares endpoints in its configuration, not in code. Each function of
// serverless.yml names its handler, such as `handler: src/orders.create`, which is the export create
// of the file src/orders, and lists the events that reach it. An event `http` of an API Gateway REST
// API names a path and a method, and an event `httpApi` of an HTTP API names both in one text, such
// as 'GET /orders/{id}'. A variable such as ${self:custom.base} in an address stands for one part
// of it. The reader of the YAML is architecture.ReadServerless, which the join step uses too.
//
// A configuration may take its functions from other files with ${file(./functions.yml)} or
// ${file(./functions.yml):functions}. The analyzer reads one file at a time, so it records what a
// file holds and where, and the join step follows the inclusions from each configuration. Every
// YAML file outside test folders that holds functions with web events, or an inclusion, records
// them:
//   - The routes of a function at the key path P carry the mount ServerlessFunction+P, such as
//     "serverless-fn:functions.createOrder". A file that is itself one function has the key path "".
//     A function in a list of maps of functions takes the key path of the list.
//   - An inclusion at the key path P is a mount named ServerlessInclude+P, whose Prefix is the
//     included file as written and whose On is the key that it selects.
//   - A function at the key path P whose handler or events hold an inclusion is a mount named
//     ServerlessDeferred+P, and the join step reads it with the included values in place.
//   - A configuration states the mount ServerlessConfig.
// Each route names the handler's file as its Owner, relative to the folder of the configuration.

// serverlessAnalyzer reads the configurations of the Serverless Framework and the YAML files that
// they may include.
type serverlessAnalyzer struct{}

func (serverlessAnalyzer) Languages() []string { return []string{architecture.LangYAML} }

// serverlessConfig is the name of a configuration of the Serverless Framework, such as
// serverless.yml or serverless-api.yaml.
var serverlessConfig = regexp.MustCompile(`(?i)^serverless[\w.-]*\.ya?ml$`)

// sampleFolder is a folder of tests or samples, whose configurations describe no real endpoints.
var sampleFolder = regexp.MustCompile(`(?i)(^|/)(tests?|__tests__|specs?|e2e|fixtures?)/`)

func (serverlessAnalyzer) Analyze(file, language string, content []byte) *architecture.FileFacts {
	facts := &architecture.FileFacts{}
	if testPath(file) || sampleFolder.MatchString(file) || len(content) > maxContent {
		return facts
	}
	config := serverlessConfig.MatchString(path.Base(file))
	// Most YAML files hold no functions: a cheap look decides before the file is read.
	text := string(content)
	if !config && !strings.Contains(text, "${file(") && !(strings.Contains(text, "handler") && strings.Contains(text, "http")) {
		return facts
	}
	guard(facts, func() {
		f := newFactSet(facts)
		architecture.ReadServerless(content, config, f.endpoint, func(mount architecture.Mount) {
			if len(facts.Mounts) < maxMounts {
				facts.Mounts = append(facts.Mounts, mount)
			}
		})
	})
	return facts
}
