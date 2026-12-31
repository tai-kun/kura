package scanner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/tai-kun/kura/internal/core/domain"
)

const (
	// ReasonInclude indicates the entry matched a Tier 1 explicit include rule.
	ReasonInclude = "include"
	// ReasonExclude indicates the entry matched a Tier 2 explicit exclude rule.
	ReasonExclude = "exclude"
	// ReasonGitignore indicates the entry was excluded by a Tier 3 .gitignore rule.
	ReasonGitignore = "gitignore"
	// ReasonGitDir indicates the .git directory was excluded because IncludeGitDir is false.
	ReasonGitDir = "git_dir"
	// ReasonDefault indicates the entry was included by default.
	ReasonDefault = "default"

	maxScanDepth = 256
)

// Option configures optional Scanner behavior.
type Option func(*Scanner)

// WithGlobalGitignorePath overrides the default global gitignore file path.
func WithGlobalGitignorePath(p string) Option {
	return func(s *Scanner) {
		s.globalGitignorePath = p
	}
}

// Scanner recursively scans configured paths using 3-tier inclusion/exclusion rules.
type Scanner struct {
	globalGitignorePath string
}

// New creates a new Scanner with the given options.
func New(opts ...Option) *Scanner {
	s := &Scanner{}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

type scanState struct {
	cfg          domain.SelectionConfig
	includeRules []patternRule
	excludeRules []patternRule
	result       *domain.DryRunScanResult
}

func isGitDirName(name string) bool {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(name, ".git")
	}
	return name == ".git"
}

func joinCleanPath(dirPath, name string) string {
	if len(dirPath) == 0 {
		return name
	}
	if os.IsPathSeparator(dirPath[len(dirPath)-1]) {
		return dirPath + name
	}
	return dirPath + string(filepath.Separator) + name
}

func joinRelSlash(dirRel, name string) string {
	if dirRel == "" {
		return name
	}
	return dirRel + "/" + name
}

func recordSkipped(result *domain.DryRunScanResult, path, reason string) {
	result.SkippedPaths = append(result.SkippedPaths, path)
	result.SkippedDetails = append(result.SkippedDetails, domain.SkippedPathDetail{
		Path:   path,
		Reason: reason,
	})
}

// Scan traverses all paths in cfg and produces the file list for restic --files-from-raw
// alongside the directory tree for GUI Dry-Run preview.
func (s *Scanner) Scan(ctx context.Context, cfg domain.SelectionConfig) (*domain.DryRunScanResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	result := &domain.DryRunScanResult{
		IncludedFiles: []string{},
		SkippedPaths:  []string{},
		Tree:          []*domain.DryRunTreeNode{},
	}

	state := &scanState{
		cfg:          cfg,
		includeRules: compilePatternList(cfg.Include, false),
		excludeRules: compilePatternList(cfg.Exclude, false),
		result:       result,
	}

	var baseLayers []gitignoreLayer
	if cfg.RespectGitignore && cfg.UseGlobalGitignore {
		if layer, ok := s.loadGlobalGitignore(result); ok {
			baseLayers = append(baseLayers, layer)
		}
	}

	for _, rawPath := range cfg.Paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		expandedPath, err := domain.ExpandHomePath(rawPath)
		if err != nil {
			recordSkipped(result, rawPath, fmt.Sprintf("failed to expand path: %v", err))
			continue
		}
		cleanPath := filepath.Clean(expandedPath)
		info, err := os.Lstat(cleanPath)
		if err != nil {
			recordSkipped(result, cleanPath, err.Error())
			continue
		}

		isSymlink := info.Mode()&os.ModeSymlink != 0
		if isSymlink || !info.IsDir() {
			node := state.evaluateRootFile(cleanPath, info, baseLayers)
			result.Tree = append(result.Tree, node)
			continue
		}

		rootNode := &domain.DryRunTreeNode{
			Name:     filepath.Base(cleanPath),
			Path:     cleanPath,
			IsDir:    true,
			Included: true,
			Reason:   ReasonDefault,
		}

		if isGitDirName(rootNode.Name) && !cfg.IncludeGitDir {
			rootNode.Included = false
			rootNode.Reason = ReasonGitDir
			result.ExcludedCount++
			result.Tree = append(result.Tree, rootNode)
			continue
		}

		root, err := os.OpenRoot(cleanPath)
		if err != nil {
			recordSkipped(result, cleanPath, err.Error())
			continue
		}
		_, walkErr := state.walkDir(ctx, root, cleanPath, "", 0, baseLayers, false, "", rootNode)
		_ = root.Close()
		if walkErr != nil {
			return nil, walkErr
		}
		result.Tree = append(result.Tree, rootNode)
	}

	return result, nil
}

func (s *Scanner) loadGlobalGitignore(result *domain.DryRunScanResult) (gitignoreLayer, bool) {
	p := s.globalGitignorePath
	if p == "" {
		if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
			p = filepath.Join(xdg, "git", "ignore")
		} else if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, ".config", "git", "ignore")
		}
	}
	if p == "" {
		return gitignoreLayer{}, false
	}

	rules, err := parseGitignoreFile(p)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			recordSkipped(result, p, fmt.Sprintf("failed to read global gitignore: %v", err))
		}
		return gitignoreLayer{}, false
	}
	if len(rules) == 0 {
		return gitignoreLayer{}, false
	}
	return newGitignoreLayer("", rules), true
}

func (st *scanState) evaluateRootFile(fullPath string, info fs.FileInfo, layers []gitignoreLayer) *domain.DryRunTreeNode {
	name := filepath.Base(fullPath)
	included, reason := st.evaluateEntry(name, false, layers, false, "")

	node := &domain.DryRunTreeNode{
		Name:     name,
		Path:     fullPath,
		IsDir:    false,
		Included: included,
		Reason:   reason,
		Size:     info.Size(),
	}

	if included {
		st.result.IncludedFiles = append(st.result.IncludedFiles, fullPath)
		st.result.TotalBytes += info.Size()
	} else {
		st.result.ExcludedCount++
	}
	return node
}

func readDirFromRoot(root *os.Root, dirRel string) ([]fs.DirEntry, error) {
	target := "."
	if dirRel != "" {
		target = filepath.FromSlash(dirRel)
	}
	f, err := root.Open(target)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return f.ReadDir(-1)
}

func (st *scanState) walkDir(
	ctx context.Context,
	root *os.Root,
	dirPath string,
	dirRel string,
	depth int,
	layers []gitignoreLayer,
	parentExcluded bool,
	parentExcludeReason string,
	dirNode *domain.DryRunTreeNode,
) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if depth > maxScanDepth {
		recordSkipped(st.result, dirPath, fmt.Sprintf("maximum scan depth (%d) exceeded", maxScanDepth))
		return false, nil
	}

	entries, err := readDirFromRoot(root, dirRel)
	if err != nil {
		recordSkipped(st.result, dirPath, err.Error())
		return false, nil //nolint:nilerr // unreadable paths are recorded in skippedPaths
	}

	if st.cfg.RespectGitignore {
		for _, entry := range entries {
			if entry.Name() == ".gitignore" {
				gitignoreRel := joinRelSlash(dirRel, ".gitignore")
				rules, parseErr := parseGitignoreFromRoot(root, gitignoreRel)
				if parseErr != nil {
					if !errors.Is(parseErr, fs.ErrNotExist) {
						recordSkipped(st.result, joinCleanPath(dirPath, ".gitignore"), fmt.Sprintf("failed to read .gitignore: %v", parseErr))
					}
				} else if len(rules) > 0 {
					nextLayers := make([]gitignoreLayer, len(layers)+1)
					copy(nextLayers, layers)
					nextLayers[len(layers)] = newGitignoreLayer(dirRel, rules)
					layers = nextLayers
				}
				break
			}
		}
	}

	hasIncludedDescendant := false
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return false, err
		}

		name := entry.Name()
		fullPath := joinCleanPath(dirPath, name)
		relPath := joinRelSlash(dirRel, name)

		// ReadDir does not follow symlinks, so entry.IsDir() is false for symlinks.
		isDir := entry.IsDir()

		if isDir && isGitDirName(name) && !st.cfg.IncludeGitDir {
			st.result.ExcludedCount++
			if !parentExcluded {
				dirNode.Children = append(dirNode.Children, &domain.DryRunTreeNode{
					Name:     name,
					Path:     fullPath,
					IsDir:    true,
					Included: false,
					Reason:   ReasonGitDir,
				})
			}
			continue
		}

		included, reason := st.evaluateEntry(relPath, isDir, layers, parentExcluded, parentExcludeReason)

		if isDir {
			child := &domain.DryRunTreeNode{
				Name:     name,
				Path:     fullPath,
				IsDir:    true,
				Included: included,
				Reason:   reason,
			}

			if included {
				subHasIncluded, err := st.walkDir(ctx, root, fullPath, relPath, depth+1, layers, false, "", child)
				if err != nil {
					return false, err
				}
				if subHasIncluded {
					hasIncludedDescendant = true
				}
				dirNode.Size += child.Size
				dirNode.Children = append(dirNode.Children, child)
				continue
			}

			if anyRuleCanMatchDescendant(st.includeRules, relPath) {
				subHasIncluded, err := st.walkDir(ctx, root, fullPath, relPath, depth+1, layers, true, reason, child)
				if err != nil {
					return false, err
				}
				if subHasIncluded {
					hasIncludedDescendant = true
					dirNode.Size += child.Size
					dirNode.Children = append(dirNode.Children, child)
				} else {
					child.Children = nil
					st.result.ExcludedCount++
					if !parentExcluded {
						dirNode.Children = append(dirNode.Children, child)
					}
				}
				continue
			}

			st.result.ExcludedCount++
			if !parentExcluded {
				dirNode.Children = append(dirNode.Children, child)
			}
			continue
		}

		if !included {
			st.result.ExcludedCount++
			if !parentExcluded {
				dirNode.Children = append(dirNode.Children, &domain.DryRunTreeNode{
					Name:     name,
					Path:     fullPath,
					IsDir:    false,
					Included: false,
					Reason:   reason,
				})
			}
			continue
		}

		info, err := entry.Info()
		if err != nil {
			recordSkipped(st.result, fullPath, err.Error())
			continue
		}

		size := info.Size()
		// Only files and symlinks are emitted to IncludedFiles because passing a directory
		// to restic --files-from-raw would cause restic to back up excluded children.
		st.result.IncludedFiles = append(st.result.IncludedFiles, fullPath)
		st.result.TotalBytes += size
		dirNode.Size += size
		hasIncludedDescendant = true
		dirNode.Children = append(dirNode.Children, &domain.DryRunTreeNode{
			Name:     name,
			Path:     fullPath,
			IsDir:    false,
			Included: true,
			Reason:   reason,
			Size:     size,
		})
	}

	return hasIncludedDescendant, nil
}

func (st *scanState) evaluateEntry(
	relPath string,
	isDir bool,
	layers []gitignoreLayer,
	parentExcluded bool,
	parentExcludeReason string,
) (bool, string) {
	if matchesAnyRule(st.includeRules, relPath, isDir) {
		return true, ReasonInclude
	}
	if parentExcluded {
		return false, parentExcludeReason
	}
	if matchesAnyRule(st.excludeRules, relPath, isDir) {
		return false, ReasonExclude
	}
	if st.cfg.RespectGitignore && isGitignored(layers, relPath, isDir) {
		return false, ReasonGitignore
	}
	return true, ReasonDefault
}
