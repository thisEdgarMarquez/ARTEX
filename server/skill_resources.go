package server

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Autumn-27/artex/agent"
)

// skillResourceExcludedDirs are directory names never copied by
// syncSkillResources, at any depth: SCM metadata and language package caches
// that can be large and are never what a skill's own instructions mean by
// "copy the script" (api-recon's SKILL.md, for one, only ever names files
// under scripts/ and wordlists/, never node_modules). A skill whose scripts
// genuinely need installed Node/Python dependencies is a known limitation of
// this feature: those dependencies are not copied, so a script that imports
// them will fail until a future version lets a skill name its own resource
// list explicitly in its frontmatter.
var skillResourceExcludedDirs = map[string]bool{
	"node_modules": true,
	".git":         true,
	"__pycache__":  true,
	".venv":        true,
	"venv":         true,
}

// syncSkillResources copies every file of skillDir except SKILL.md (already
// injected into the model's context as text by the Skill meta-tool) into
// workDir/skills/<base(skillDir)>, so Bash and the confined file tools —
// which only ever reach tc.WorkingDir, in sandbox mode or not — can read the
// scripts, wordlists and other resources a skill's own instructions assume
// are reachable.
//
// Idempotent and cheap to call again: if the destination already exists, it
// returns immediately without walking the source tree again. A skill's
// content does not change during a task run, and tc.WorkingDir is itself
// already specific to one worker intent / the main agent / one chat session,
// so this is at most one real copy per skill per such run.
//
// Symlinks inside skillDir are never followed (defense in depth: a symlink
// could point outside the skill's own directory). Directories named in
// skillResourceExcludedDirs are skipped entirely, at any depth.
func syncSkillResources(skillDir, workDir string) error {
	if skillDir == "" || workDir == "" {
		return nil
	}
	dest := filepath.Join(workDir, "skills", filepath.Base(skillDir))
	if _, err := os.Stat(dest); err == nil {
		return nil // already synced for this run
	} else if !os.IsNotExist(err) {
		return err
	}

	var copyErr error
	if err := agent.RunAsFileToolIdentity(func() {
		copyErr = copySkillTree(skillDir, dest)
	}); err != nil {
		return err
	}
	return copyErr
}

func copySkillTree(skillDir, dest string) error {
	return filepath.WalkDir(skillDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(skillDir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if d.IsDir() {
			if skillResourceExcludedDirs[d.Name()] {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dest, rel), 0o755)
		}
		if rel == "SKILL.md" {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil // symlinks and other non-regular entries are never copied
		}
		return copyFile(path, filepath.Join(dest, rel))
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Close()
}
