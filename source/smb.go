package source

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/hirochachacha/go-smb2"
)

type SMBOptions struct{ Address, Share, User, Password, Domain string }

func Connect(ctx context.Context, options SMBOptions) (*Directory, error) {
	host := strings.TrimSpace(options.Address)
	shareName, dir, _ := strings.Cut(strings.Trim(strings.ReplaceAll(options.Share, `\`, "/"), "/"), "/")
	if host == "" || shareName == "" || dir != "" && !fs.ValidPath(dir) {
		return nil, errors.New("请填写服务器和共享目录")
	}
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = net.JoinHostPort(strings.Trim(host, "[]"), "445")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	conn, err := new(net.Dialer).DialContext(ctx, "tcp", host)
	if err != nil {
		return nil, err
	}
	dialer := smb2.Dialer{Initiator: &smb2.NTLMInitiator{User: options.User, Password: options.Password, Domain: options.Domain}}
	session, err := dialer.DialContext(ctx, conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	share, err := session.WithContext(ctx).Mount(shareName)
	if err != nil {
		conn.Close()
		return nil, err
	}
	share = share.WithContext(context.Background())
	tree := share.DirFS(dir)
	stream, err := serveFiles(tree)
	if err != nil {
		conn.Close()
		return nil, err
	}
	return &Directory{ID: "smb:" + options.Domain + "/" + options.User + "@" + host + "/" + path.Join(shareName, dir), Name: host + " / " + path.Join(shareName, dir), FS: tree, Location: stream.location, Release: func() error {
		stream.server.Close()
		conn.SetDeadline(time.Now().Add(time.Second))
		share.Umount()
		session.Logoff()
		return conn.Close()
	}}, nil
}

type bridge struct {
	server *http.Server
	base   string
	files  sync.Map
}

func (stream *bridge) location(name string) (string, error) {
	if !fs.ValidPath(name) || strings.Contains(name, `\`) {
		return "", fs.ErrInvalid
	}
	route := "/" + rand.Text() + path.Ext(name)
	key, _ := stream.files.LoadOrStore("key:"+name, route)
	stream.files.Store(key, name)
	return stream.base + key.(string), nil
}
func serveFiles(tree fs.FS) (*bridge, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	stream := &bridge{base: "http://" + listener.Addr().String()}
	stream.server = &http.Server{ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		name, ok := stream.files.Load(request.URL.Path)
		if !ok || request.Method != "GET" && request.Method != "HEAD" {
			http.NotFound(writer, request)
			return
		}
		file, err := tree.Open(name.(string))
		if err != nil {
			http.NotFound(writer, request)
			return
		}
		defer file.Close()
		reader, ok := file.(io.ReadSeeker)
		info, err := file.Stat()
		if !ok || err != nil || !info.Mode().IsRegular() {
			http.Error(writer, "unavailable", http.StatusBadGateway)
			return
		}
		http.ServeContent(writer, request, info.Name(), info.ModTime(), reader)
	})}
	go stream.server.Serve(listener)
	return stream, nil
}
