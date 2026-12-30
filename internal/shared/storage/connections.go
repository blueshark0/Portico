package storage

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync"

	_ "modernc.org/sqlite"
)

type ConnectionConfig struct {
	Name        string
	Driver      string
	DSN         string
	MaxOpenConn int
	MaxIdleConn int
}

var connections = struct {
	sync.RWMutex
	dbs map[string]*sql.DB
	// 按注册顺序记录名称，供关闭连接池时逆序遍历。
	order []string
}{dbs: make(map[string]*sql.DB)}

// OpenConnections 注册失败时只关闭本次已成功注册的连接池。
func OpenConnections(configs []ConnectionConfig) error {
	opened := make([]string, 0, len(configs))
	for _, config := range configs {
		if err := OpenConnection(config); err != nil {
			for _, name := range opened {
				_ = CloseConnection(name)
			}
			return err
		}
		opened = append(opened, config.Name)
	}
	return nil
}

func OpenConnection(config ConnectionConfig) error {
	if config.Name == "" {
		return errors.New("database connection name is empty")
	}
	if config.Driver == "" {
		return fmt.Errorf("database driver is empty for connection %q", config.Name)
	}

	db, err := sql.Open(config.Driver, config.DSN)
	if err != nil {
		return fmt.Errorf("open database connection %q: %w", config.Name, err)
	}
	maxOpen := config.MaxOpenConn
	if maxOpen == 0 {
		maxOpen = 100
	}
	maxIdle := config.MaxIdleConn
	if maxIdle == 0 {
		maxIdle = 20
	}
	db.SetMaxOpenConns(maxOpen)
	db.SetMaxIdleConns(maxIdle)

	connections.Lock()
	defer connections.Unlock()
	if _, exists := connections.dbs[config.Name]; exists {
		_ = db.Close()
		return fmt.Errorf("database connection %q is already registered", config.Name)
	}
	connections.dbs[config.Name] = db
	connections.order = append(connections.order, config.Name)
	return nil
}

func DB(name string) (*sql.DB, error) {
	connections.RLock()
	db, ok := connections.dbs[name]
	connections.RUnlock()
	if !ok {
		return nil, fmt.Errorf("database connection %q is not registered", name)
	}
	return db, nil
}

// CloseConnection 忽略未注册的名称，允许重复清理。
func CloseConnection(name string) error {
	connections.Lock()
	db, ok := connections.dbs[name]
	if ok {
		delete(connections.dbs, name)
		connections.order = slices.DeleteFunc(connections.order, func(n string) bool { return n == name })
	}
	connections.Unlock()
	if !ok {
		return nil
	}
	return db.Close()
}

// CloseConnections 从最后注册的连接池开始关闭，让只读池先于写入池退出。
// SQLite 需要最后关闭的连接可写，才能完成最终检查点并清理 -wal 和 -shm 文件。
func CloseConnections() error {
	connections.Lock()
	dbs := connections.dbs
	order := connections.order
	connections.dbs = make(map[string]*sql.DB)
	connections.order = nil
	connections.Unlock()

	errs := make([]error, 0, len(dbs))
	for _, name := range slices.Backward(order) {
		if err := dbs[name].Close(); err != nil {
			errs = append(errs, fmt.Errorf("close database connection %q: %w", name, err))
		}
	}
	return errors.Join(errs...)
}
