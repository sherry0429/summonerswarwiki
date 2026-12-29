package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sherry0429/summonerswarwiki/src/internal/auth"
	"github.com/sherry0429/summonerswarwiki/src/internal/db"
	"github.com/sherry0429/summonerswarwiki/src/internal/server"
	"github.com/sherry0429/summonerswarwiki/src/internal/store"
)

func main() {
	os.Exit(run(os.Args[1:], embeddedFS, os.Stdout, os.Stderr))
}

func run(args []string, assets fs.FS, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("sw-server", flag.ContinueOnError)
	flags.SetOutput(stderr)
	host := flags.String("host", "127.0.0.1", "bind address")
	port := flags.Int("port", 7799, "port (0 = random)")
	root := flags.String("root", "", "data directory containing summonerswar.db")
	dbPathFlag := flags.String("db", os.Getenv("SW_DB_PATH"), "SQLite database path (default: src/db/summonerswar.db in the repository)")
	resetData := flags.Bool("reset-data", false, "overwrite the database with the embedded seed before starting")
	basePathFlag := flags.String("base-path", os.Getenv("SW_BASE_PATH"), "reverse-proxy sub-path, e.g. /swapii")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	basePath := server.NormalizeBasePath(*basePathFlag)
	logger := log.New(stdout, "", 0)

	var databasePath string
	if *dbPathFlag != "" {
		abs, err := filepath.Abs(*dbPathFlag)
		if err != nil {
			fmt.Fprintf(stderr, "数据库路径无效: %v\n", err)
			return 1
		}
		databasePath = abs
	} else if *root != "" {
		rootAbs, err := filepath.Abs(*root)
		if err != nil {
			fmt.Fprintf(stderr, "数据目录无效: %v\n", err)
			return 1
		}
		databasePath = filepath.Join(rootAbs, "summonerswar.db")
	} else {
		abs, err := defaultDatabasePath()
		if err != nil {
			fmt.Fprintf(stderr, "数据库路径无效: %v\n", err)
			return 1
		}
		databasePath = abs
	}
	if initialized, err := ensureSeedDatabase(assets, databasePath, *resetData); err != nil {
		fmt.Fprintf(stderr, "初始化数据库失败: %v\n", err)
		return 1
	} else if initialized {
		logger.Printf("database initialized from embedded seed: %s", databasePath)
	}
	handle, err := db.Open(databasePath)
	if err != nil {
		fmt.Fprintf(stderr, "无法打开数据库 %s: %v\n", databasePath, err)
		return 1
	}
	defer handle.Close()
	version, err := db.UserVersion(handle)
	if err != nil {
		fmt.Fprintf(stderr, "读取数据库版本失败: %v\n", err)
		return 1
	}
	if version != db.SchemaVersion {
		fmt.Fprintf(stderr,
			"数据库 schema 版本不兼容（当前 %d，需要 %d）：%s\n"+
				"请用 python3 tools/build_sqlite.py 重建数据库，或删除该文件让程序从内置种子初始化。\n",
			version, db.SchemaVersion, databasePath)
		return 1
	}

	placeholder, err := fs.ReadFile(assets, "web/placeholder.svg")
	if err != nil {
		placeholder = []byte(store.DefaultPlaceholderSVG)
	}

	authStore := auth.New(handle)
	adminToken, err := authStore.AdminToken()
	if err != nil {
		fmt.Fprintf(stderr, "读取 admin token 失败: %v\n", err)
		return 1
	}
	logf := func(msg string) { logger.Print(msg) }

	dataStore, err := store.New(store.Options{
		DB:             handle,
		DBPath:         databasePath,
		DBExternal:     true,
		DatabaseName:   filepath.Base(databasePath),
		PlaceholderSVG: placeholder,
		URLPrefix:      basePath,
		Logf:           logf,
	})
	if err != nil {
		fmt.Fprintf(stderr, "加载数据失败: %v\n", err)
		return 1
	}
	logger.Printf("admin token: %s", adminToken)

	handler := server.New(server.Options{
		Store:          dataStore,
		Auth:           authStore,
		WebFS:          assets,
		WebRoot:        "web",
		PlaceholderSVG: placeholder,
		BasePath:       basePath,
		Logf:           logf,
	})

	listenAddr := net.JoinHostPort(*host, strconv.Itoa(*port))
	listener, err := net.Listen("tcp", listenAddr)
	if err != nil {
		fmt.Fprintf(stderr, "监听 %s 失败: %v\n", listenAddr, err)
		return 1
	}
	actualPort := *port
	if tcpAddr, ok := listener.Addr().(*net.TCPAddr); ok {
		actualPort = tcpAddr.Port
	}
	shownHost := *host
	if shownHost == "0.0.0.0" || shownHost == "::" {
		shownHost = "127.0.0.1"
	}
	shownURL := "http://" + net.JoinHostPort(shownHost, strconv.Itoa(actualPort)) +
		strings.TrimRight(basePath, "/") + "/"
	fmt.Fprintf(stdout, "\n  Summoners War monster lookup → %s\n\n", shownURL)

	httpServer := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- httpServer.Serve(listener)
	}()

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			fmt.Fprintf(stderr, "服务异常退出: %v\n", err)
			return 1
		}
	case <-stop:
		fmt.Fprintln(stdout, "\nshutting down…")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(ctx)
	}
	return 0
}

func ensureSeedDatabase(assets fs.FS, dbPath string, reset bool) (bool, error) {
	if info, err := os.Stat(dbPath); err == nil && info.Size() > 0 && !reset {
		return false, nil
	}
	data, err := fs.ReadFile(assets, "db/summonerswar.db")
	if err != nil {
		return false, err
	}
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	file, err := os.CreateTemp(dir, ".summonerswar-*.db")
	if err != nil {
		return false, err
	}
	tmp := file.Name()
	cleanup := func() { _ = os.Remove(tmp) }
	if _, err := file.Write(data); err != nil {
		file.Close()
		cleanup()
		return false, err
	}
	if err := file.Close(); err != nil {
		cleanup()
		return false, err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		cleanup()
		return false, err
	}
	if err := os.Rename(tmp, dbPath); err != nil {
		cleanup()
		return false, err
	}
	return true, nil
}

// defaultDatabasePath keeps the repository database at src/db/summonerswar.db,
// while still working when the service is started from the src directory or
// when an older ./summonerswar.db already exists.
func defaultDatabasePath() (string, error) {
	candidates := []string{
		filepath.Join("src", "db", "summonerswar.db"),
		filepath.Join("db", "summonerswar.db"),
		"summonerswar.db",
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Size() > 0 {
			return filepath.Abs(candidate)
		}
	}
	return filepath.Abs(candidates[0])
}
