package context

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Skill 定义从 SKILL.md 的结构
type Skill struct {
	Name        string
	Description string
	Body        string
}

// SkillLoader 加载器
type SkillLoader struct {
	workDir string
}

func NewSkillLoader(workDir string) *SkillLoader {
	return &SkillLoader{workDir: workDir}
}

func (s *SkillLoader) LoadAll() string {
	// 从指定目录下的 .qw-claw/skills 解析 SKILL.md 文件
	skillBaseDir := filepath.Join(s.workDir, ".qw-claw", "skills")

	if _, err := os.Stat(skillBaseDir); os.IsNotExist(err) {
		return ""
	}

	var skillBuilder strings.Builder
	skillBuilder.WriteString("\\n### 可用专业技能 (Agent Skills)\\n")
	skillBuilder.WriteString("以下是你拥有的标准化外挂技能，请在符合 description 描述的场景下严格遵循其正文指令：\n\n")

	// 遍历查找 SKILL.md
	err := filepath.WalkDir(skillBaseDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// 仅处理名为 SKILL.md 的文件
		if !d.IsDir() && d.Name() == "SKILL.md" {
			content, err := os.ReadFile(path)
			if err == nil {
				skill := parseSkillMD(string(content))

				// 将解析后的技能按结构注入
				skillBuilder.WriteString(fmt.Sprintf("#### 技能名称: %s\n", skill.Name))
				skillBuilder.WriteString(fmt.Sprintf("**触发条件**: %s\n\n", skill.Description))
				skillBuilder.WriteString("**执行指南**:\n")
				skillBuilder.WriteString(skill.Body)
				skillBuilder.WriteString("\n\n---\n")
			}
		}
		return nil
	})

	if err != nil || skillBuilder.Len() < 100 {
		return ""
	}
	return skillBuilder.String()
}

// parseSkillMD 解析带有 YAML Frontmatter 的 md 内容
func parseSkillMD(content string) Skill {
	skill := Skill{
		Name:        "Unknown Skill",
		Description: "No description provided.",
		Body:        content, // 将全量内容作为 body
	}

	// 简单解析 YAML Frontmatter (以 --- 包裹)
	if strings.HasPrefix(content, "---\n") || strings.HasPrefix(content, "---\r\n") {
		parts := strings.SplitN(content, "---", 3)
		if len(parts) == 3 {
			frontmatter := parts[1]

			// parts[0] 是 ---，parts[1] 是 frontmatter，parts[2] 是 body
			skill.Body = strings.TrimSpace(parts[2])

			// 逐行提取 metadata
			lines := strings.Split(frontmatter, "\n")
			for _, line := range lines {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "name:") {
					skill.Name = strings.TrimSpace(strings.TrimPrefix(line, "name:"))
				} else if strings.HasPrefix(line, "description:") {
					skill.Description = strings.TrimSpace(strings.TrimPrefix(line, "description:"))
				}
			}
		}
	}

	return skill
}
