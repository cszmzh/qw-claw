package tools

import (
	"context"
	"errors"
	"path/filepath"
)

type workDirKey struct{}

// WithWorkDir 将当前 Session 的工作区写入 ctx，工具执行时从中读取
func WithWorkDir(ctx context.Context, dir string) context.Context {
	return context.WithValue(ctx, workDirKey{}, dir)
}

// WorkDirFrom 取出当前会话的工作区，供工具包外部（如子智能体组装提示词）使用
func WorkDirFrom(ctx context.Context) (string, error) {
	return workDirFrom(ctx)
}

// workDirFrom 取出当前会话的工作区；缺失时报错，避免落到进程当前目录
func workDirFrom(ctx context.Context) (string, error) {
	dir, _ := ctx.Value(workDirKey{}).(string)
	if dir == "" {
		return "", errors.New("当前上下文未绑定工作区")
	}
	return dir, nil
}

// resolvePath 绝对路径原样使用，相对路径从会话工作区算起
func resolvePath(ctx context.Context, p string) (string, error) {
	if filepath.IsAbs(p) {
		return filepath.Clean(p), nil
	}
	dir, err := workDirFrom(ctx)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, p), nil
}
