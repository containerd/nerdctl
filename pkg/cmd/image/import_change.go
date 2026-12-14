/*
   Copyright The containerd Authors.

   Licensed under the Apache License, Version 2.0 (the "License");
   you may not use this file except in compliance with the License.
   You may obtain a copy of the License at

       http://www.apache.org/licenses/LICENSE-2.0

   Unless required by applicable law or agreed to in writing, software
   distributed under the License is distributed on an "AS IS" BASIS,
   WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
   See the License for the specific language governing permissions and
   limitations under the License.
*/

package image

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/docker/go-connections/nat"
	"github.com/moby/buildkit/frontend/dockerfile/instructions"
	"github.com/moby/buildkit/frontend/dockerfile/parser"
	"github.com/moby/buildkit/frontend/dockerfile/shell"
	"github.com/moby/sys/signal"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// applyChanges uses BuildKit's Dockerfile parser so --change takes the same syntax as build.
func applyChanges(cfg *ocispec.ImageConfig, changes []string) error {
	for _, c := range changes {
		if err := applyChange(cfg, c); err != nil {
			return fmt.Errorf("invalid --change %q: %w", c, err)
		}
	}
	return nil
}

func applyChange(cfg *ocispec.ImageConfig, change string) error {
	cmd, escape, err := parseInstruction(change)
	if err != nil || cmd == nil {
		return err
	}
	lex := shell.NewLex(escape)
	if err := expand(cfg, lex, cmd); err != nil {
		return err
	}
	return dispatch(cfg, lex, cmd)
}

// parseInstruction rejects more than one instruction, so a change cannot smuggle in a second.
func parseInstruction(change string) (any, rune, error) {
	res, err := parser.Parse(strings.NewReader(change))
	if err != nil {
		return nil, 0, err
	}
	switch len(res.AST.Children) {
	case 0:
		return nil, 0, nil
	case 1:
	default:
		return nil, 0, fmt.Errorf("must be a single instruction, got %d", len(res.AST.Children))
	}
	cmd, err := instructions.ParseInstruction(res.AST.Children[0])
	return cmd, res.EscapeToken, err
}

// expand is needed because the parser hands back raw, unexpanded words.
func expand(cfg *ocispec.ImageConfig, lex *shell.Lex, cmd any) error {
	expandable, ok := cmd.(interface {
		Expand(instructions.SingleWordExpander) error
	})
	if !ok {
		return nil
	}
	env := shell.EnvsFromSlice(cfg.Env)
	return expandable.Expand(func(word string) (string, error) {
		w, _, err := lex.ProcessWord(word, env)
		return w, err
	})
}

func expandWords(cfg *ocispec.ImageConfig, lex *shell.Lex, words []string) ([]string, error) {
	env := shell.EnvsFromSlice(cfg.Env)
	var out []string
	for _, w := range words {
		ws, err := lex.ProcessWords(w, env)
		if err != nil {
			return nil, err
		}
		out = append(out, ws...)
	}
	return out, nil
}

// dispatch's type switch is the allow-list: anything that builds rather than describes has no case.
func dispatch(cfg *ocispec.ImageConfig, lex *shell.Lex, cmd any) error {
	switch c := cmd.(type) {
	case *instructions.CmdCommand:
		cfg.Cmd = cmdLine(c.ShellDependantCmdLine)
	case *instructions.EntrypointCommand:
		cfg.Entrypoint = cmdLine(c.ShellDependantCmdLine)
	case *instructions.EnvCommand:
		for _, kv := range c.Env {
			cfg.Env = setEnv(cfg.Env, kv.Key, kv.Value)
		}
	case *instructions.LabelCommand:
		if cfg.Labels == nil && len(c.Labels) > 0 {
			cfg.Labels = map[string]string{}
		}
		for _, kv := range c.Labels {
			cfg.Labels[kv.Key] = kv.Value
		}
	case *instructions.ExposeCommand:
		ports, err := expandWords(cfg, lex, c.Ports)
		if err != nil {
			return err
		}
		exposed, _, err := nat.ParsePortSpecs(ports)
		if err != nil {
			return err
		}
		if cfg.ExposedPorts == nil && len(exposed) > 0 {
			cfg.ExposedPorts = map[string]struct{}{}
		}
		for p := range exposed {
			cfg.ExposedPorts[string(p)] = struct{}{}
		}
	case *instructions.VolumeCommand:
		for _, v := range c.Volumes {
			if v == "" {
				return errors.New("VOLUME specified can not be an empty string")
			}
		}
		if cfg.Volumes == nil && len(c.Volumes) > 0 {
			cfg.Volumes = map[string]struct{}{}
		}
		for _, v := range c.Volumes {
			cfg.Volumes[v] = struct{}{}
		}
	case *instructions.UserCommand:
		cfg.User = c.User
	case *instructions.WorkdirCommand:
		if c.Path == "" {
			return errors.New("WORKDIR can not be an empty string")
		}
		dir := path.Clean(c.Path)
		if !path.IsAbs(dir) {
			dir = path.Join("/", cfg.WorkingDir, dir)
		}
		cfg.WorkingDir = dir
	case *instructions.StopSignalCommand:
		if _, err := signal.ParseSignal(c.Signal); err != nil {
			return err
		}
		cfg.StopSignal = c.Signal
	default:
		return fmt.Errorf("the %s instruction is not supported by import", instructionName(cmd))
	}
	return nil
}

func cmdLine(c instructions.ShellDependantCmdLine) []string {
	if len(c.CmdLine) == 0 {
		return nil
	}
	if c.PrependShell {
		return append([]string{"/bin/sh", "-c"}, c.CmdLine...)
	}
	return c.CmdLine
}

// instructionName handles FROM separately: it parses to a stage, which has no Name.
func instructionName(cmd any) string {
	switch c := cmd.(type) {
	case instructions.Command:
		return strings.ToUpper(c.Name())
	case *instructions.Stage:
		return "FROM"
	default:
		return fmt.Sprintf("%T", cmd)
	}
}

func setEnv(env []string, key, val string) []string {
	entry := key + "=" + val
	prefix := key + "="
	for i, e := range env {
		if strings.HasPrefix(e, prefix) {
			env[i] = entry
			return env
		}
	}
	return append(env, entry)
}
