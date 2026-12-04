package context

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// skill 定义从 SKILL.md 解析出的结构，仅在本包内使用
type skill struct {
	name        string
	description string
	body        string
}

// SkillLoader 加载器：系统提示只放技能目录，正文由 skill 工具按名称加载
type SkillLoader struct {
	workDir string
}

func NewSkillLoader(workDir string) *SkillLoader {
	return &SkillLoader{workDir: workDir}
}

// Catalog 只列出技能名称与触发条件，没有技能时返回空字符串
func (s *SkillLoader) Catalog() string {
	skills := s.scan()
	if len(skills) == 0 {
		return ""
	}

	var skillBuilder strings.Builder
	skillBuilder.WriteString("\n### 可用专业技能 (Agent Skills)\n")
	skillBuilder.WriteString("以下只列出技能名称和触发条件。当前任务符合某个技能的触发条件时，先调用 skill 工具传入技能名称加载执行指南，再严格按指南执行；不相关的技能不要加载。\n\n")
	for _, sk := range skills {
		skillBuilder.WriteString(fmt.Sprintf("- **%s**: %s\n", sk.name, sk.description))
	}
	return skillBuilder.String()
}

// Load 按名称返回技能正文；找不到时报错并列出已有技能名
func (s *SkillLoader) Load(name string) (string, error) {
	skills := s.scan()
	names := make([]string, 0, len(skills))
	for _, sk := range skills {
		if sk.name == name {
			return fmt.Sprintf("# 技能: %s\n\n%s", sk.name, sk.body), nil
		}
		names = append(names, sk.name)
	}
	if len(names) == 0 {
		return "", fmt.Errorf("当前工作区没有任何技能")
	}
	return "", fmt.Errorf("技能 '%s' 不存在，可用技能: %s", name, strings.Join(names, ", "))
}

// scan 解析工作区 .claw/skills 下的全部 SKILL.md
func (s *SkillLoader) scan() []skill {
	skillBaseDir := filepath.Join(s.workDir, ".claw", "skills")
	if _, err := os.Stat(skillBaseDir); os.IsNotExist(err) {
		return nil
	}

	var skills []skill
	_ = filepath.WalkDir(skillBaseDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || d.Name() != "SKILL.md" {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		parsed := parseSkillMD(string(content))
		if parsed.name == "" {
			parsed.name = filepath.Base(filepath.Dir(path))
		}
		skills = append(skills, parsed)
		return nil
	})
	return skills
}

// parseSkillMD 解析带有 YAML Frontmatter 的 md 内容；未声明 name 时留空，由调用方用目录名兜底
func parseSkillMD(content string) skill {
	parsed := skill{
		description: "No description provided.",
		body:        content, // 将全量内容作为 body
	}

	// 简单解析 YAML Frontmatter (以 --- 包裹)
	if strings.HasPrefix(content, "---\n") || strings.HasPrefix(content, "---\r\n") {
		parts := strings.SplitN(content, "---", 3)
		if len(parts) == 3 {
			frontmatter := parts[1]

			// parts[0] 是 ---，parts[1] 是 frontmatter，parts[2] 是 body
			parsed.body = strings.TrimSpace(parts[2])

			// 逐行提取 metadata
			lines := strings.Split(frontmatter, "\n")
			for _, line := range lines {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "name:") {
					parsed.name = strings.TrimSpace(strings.TrimPrefix(line, "name:"))
				} else if strings.HasPrefix(line, "description:") {
					parsed.description = strings.TrimSpace(strings.TrimPrefix(line, "description:"))
				}
			}
		}
	}

	return parsed
}
