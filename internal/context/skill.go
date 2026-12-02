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

// SkillLoader 加载器
type SkillLoader struct {
	workDir string
}

func NewSkillLoader(workDir string) *SkillLoader {
	return &SkillLoader{workDir: workDir}
}

func (s *SkillLoader) LoadAll() string {
	// 从指定目录下的 .claw/skills 解析 SKILL.md 文件
	skillBaseDir := filepath.Join(s.workDir, ".claw", "skills")

	if _, err := os.Stat(skillBaseDir); os.IsNotExist(err) {
		return ""
	}

	var skillBuilder strings.Builder
	skillBuilder.WriteString("\n### 可用专业技能 (Agent Skills)\n")
	skillBuilder.WriteString("以下是你拥有的标准化外挂技能，请在符合 description 描述的场景下严格遵循其正文指令：\n\n")

	// 遍历查找 SKILL.md
	found := 0
	err := filepath.WalkDir(skillBaseDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// 仅处理名为 SKILL.md 的文件
		if !d.IsDir() && d.Name() == "SKILL.md" {
			content, err := os.ReadFile(path)
			if err == nil {
				parsed := parseSkillMD(string(content))

				// 将解析后的技能按结构注入
				skillBuilder.WriteString(fmt.Sprintf("#### 技能名称: %s\n", parsed.name))
				skillBuilder.WriteString(fmt.Sprintf("**触发条件**: %s\n\n", parsed.description))
				skillBuilder.WriteString("**执行指南**:\n")
				skillBuilder.WriteString(parsed.body)
				skillBuilder.WriteString("\n\n---\n")
				found++
			}
		}
		return nil
	})

	if err != nil || found == 0 {
		return ""
	}
	return skillBuilder.String()
}

// parseSkillMD 解析带有 YAML Frontmatter 的 md 内容
func parseSkillMD(content string) skill {
	parsed := skill{
		name:        "Unknown Skill",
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
