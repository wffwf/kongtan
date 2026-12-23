package store

import "errors"

// ErrNotFound 统一的"记录不存在"错误。
var ErrNotFound = errors.New("not found")

// ErrConflict 统一的"约束冲突"错误（如组内有域名不可删）。
var ErrConflict = errors.New("conflict")
