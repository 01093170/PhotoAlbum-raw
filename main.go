package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"

	"photoalbum/internal/api"
	"photoalbum/internal/config"
	"photoalbum/internal/service"
	"photoalbum/internal/storage/sqlite"
)

func main() {
	// 加载或初始化配置
	cfg, err := config.LoadOrInit()
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("配置加载成功，服务将运行在端口 %d\n", cfg.Port)
	fmt.Printf("图片存储路径: %s\n", cfg.StoragePath)

	// 创建按原始文件夹结构镜像的 library 目录，供 Billfish 等本地素材软件直接索引
	libraryRoot := service.LibraryRoot(cfg.StoragePath)
	if err := os.MkdirAll(libraryRoot, 0755); err != nil {
		fmt.Fprintf(os.Stderr, "错误: 创建 library 目录失败: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Billfish 索引目录: %s\n", libraryRoot)

	dbPath := filepath.Join(cfg.StoragePath, "photoalbum.db")
	repo, err := sqlite.New(dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "错误: 初始化数据库失败: %v\n", err)
		os.Exit(1)
	}
	defer repo.Close()

	photoService := service.NewPhotoService(repo, cfg.StoragePath)
	app := api.NewRouterWithStatic(cfg, webFS, photoService)

	addr := fmt.Sprintf(":%d", cfg.Port)
	if host := preferredLANIP(); host != "" {
		fmt.Printf("HTTP 服务已启动: http://%s%s\n", host, addr)
	} else {
		fmt.Printf("HTTP 服务已启动: http://127.0.0.1%s\n", addr)
	}
	if err := http.ListenAndServe(addr, app); err != nil {
		fmt.Fprintf(os.Stderr, "错误: HTTP 服务启动失败: %v\n", err)
		os.Exit(1)
	}
}

func preferredLANIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}

	var fallback string
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok || ipNet.IP == nil || ipNet.IP.IsLoopback() {
			continue
		}

		ip := ipNet.IP.To4()
		if ip == nil || !isPrivateIPv4(ip) {
			continue
		}

		if ip[0] == 192 && ip[1] == 168 {
			return ip.String()
		}
		if fallback == "" {
			fallback = ip.String()
		}
	}

	return fallback
}

func isPrivateIPv4(ip net.IP) bool {
	return ip[0] == 10 ||
		(ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31) ||
		(ip[0] == 192 && ip[1] == 168)
}
