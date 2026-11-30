package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/md5"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
)

var manifestChecksum = regexp.MustCompile(`(?m)^(checksum[ \t]*=[ \t]*)[a-fA-F0-9]{32}([ \t]*\r?)$`)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "需要提供输入和输出 FPK 路径")
		os.Exit(2)
	}
	if err := fixPackage(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func fixPackage(input, output string) error {
	src, err := os.Open(input)
	if err != nil {
		return err
	}
	defer src.Close()

	dst, err := os.Create(output)
	if err != nil {
		return err
	}
	defer dst.Close()
	if err := rewriteGzip(src, dst, false); err != nil {
		return err
	}
	return dst.Close()
}

func rewriteTar(src io.Reader, dst io.Writer, app bool) error {
	reader := tar.NewReader(src)
	writer := tar.NewWriter(dst)
	var appChecksum string
	updatedManifest := false
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		name := path.Clean(header.Name)
		var content io.Reader = reader
		switch header.Typeflag {
		case tar.TypeDir:
			header.Mode = 0755
		case tar.TypeReg, tar.TypeRegA:
			header.Mode = 0644
			// bin/ 里的都是外部工具（ffprobe、ffmpeg 等），一律需要执行位，
			// 按目录授权，避免以后新增工具时漏掉。
			if (!app && strings.HasPrefix(name, "cmd/")) ||
				(app && (name == "server/croon-server" || strings.HasPrefix(name, "server/bin/"))) {
				header.Mode = 0755
			}
			if !app && name == "app.tgz" {
				var archive bytes.Buffer
				if err := rewriteGzip(reader, &archive, true); err != nil {
					return fmt.Errorf("修正 app.tgz 权限: %w", err)
				}
				// 飞牛 manifest 的 checksum 字段要求填写 app.tgz 的 MD5。
				appChecksum = fmt.Sprintf("%x", md5.Sum(archive.Bytes()))
				header.Size = int64(archive.Len())
				delete(header.PAXRecords, "size")
				content = &archive
			} else if !app && name == "manifest" {
				manifest, err := io.ReadAll(reader)
				if err != nil {
					return err
				}
				if appChecksum == "" || !manifestChecksum.Match(manifest) {
					return fmt.Errorf("FPK 缺少 app.tgz 或 manifest 校验字段")
				}
				manifest = manifestChecksum.ReplaceAll(manifest, []byte("${1}"+appChecksum+"${2}"))
				header.Size = int64(len(manifest))
				delete(header.PAXRecords, "size")
				content = bytes.NewReader(manifest)
				updatedManifest = true
			}
		}
		if err := writer.WriteHeader(header); err != nil {
			return err
		}
		if _, err := io.Copy(writer, content); err != nil {
			return err
		}
	}
	if !app && !updatedManifest {
		return fmt.Errorf("FPK 缺少 manifest")
	}
	return writer.Close()
}

func rewriteGzip(src io.Reader, dst io.Writer, app bool) error {
	reader, err := gzip.NewReader(src)
	if err != nil {
		return err
	}
	defer reader.Close()

	writer := gzip.NewWriter(dst)
	if err := rewriteTar(reader, writer, app); err != nil {
		return err
	}
	// 读到 gzip 结尾以校验原始压缩包的校验和。
	if _, err := io.Copy(io.Discard, reader); err != nil {
		return err
	}
	return writer.Close()
}
