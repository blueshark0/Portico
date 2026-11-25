package application

import "errors"

var ErrRemoteSnapshotNotFound = errors.New("remote snapshot not found")

// ErrSnapshotFromNewerVersion 表示云端快照由更新版本的 Portico 生成，本版本无法安全解读。
var ErrSnapshotFromNewerVersion = errors.New("云端配置由更新版本的 Portico 生成，请先升级本机 Portico")
