package preview

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/disintegration/imaging"
	"github.com/google/uuid"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const defaultThumbSize = 512

type Generator struct {
	cacheDir    string
	logger      *slog.Logger
	magickPath  string
	convertPath string
	gsPath      string
}

func NewGenerator(cacheDir string, logger *slog.Logger) *Generator {
	return &Generator{
		cacheDir:    cacheDir,
		logger:      logger,
		magickPath:  lookupPath("magick"),
		convertPath: lookupPath("convert"),
		gsPath:      lookupPath("gs"),
	}
}

func (g *Generator) CacheDir() string {
	return g.cacheDir
}

func (g *Generator) ThumbnailPath(assetID uuid.UUID) string {
	return filepath.Join(g.cacheDir, assetID.String()+".jpg")
}

func (g *Generator) GenerateThumbnail(ctx context.Context, inputPath, outputPath string) error {
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
		return err
	}

	ext := strings.ToLower(filepath.Ext(inputPath))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".bmp", ".tif", ".tiff", ".gif", ".webp":
		return g.generateRasterThumbnail(inputPath, outputPath)
	case ".svg":
		return g.generateWithExternal(ctx, inputPath, outputPath)
	case ".psd", ".eps", ".ai", ".pdf":
		if err := g.generateWithExternal(ctx, inputPath, outputPath); err == nil {
			return nil
		} else if ext == ".eps" || ext == ".pdf" {
			return g.generateViaGhostscript(ctx, inputPath, outputPath)
		}
		return fmt.Errorf("no supported converter available for %s", ext)
	default:
		// Some raster formats decode without extension-specific handlers.
		return g.generateRasterThumbnail(inputPath, outputPath)
	}
}

func (g *Generator) generateRasterThumbnail(inputPath, outputPath string) error {
	img, err := imaging.Open(inputPath, imaging.AutoOrientation(true))
	if err != nil {
		return err
	}
	fitted := imaging.Fit(img, defaultThumbSize, defaultThumbSize, imaging.Lanczos)
	canvas := imaging.New(defaultThumbSize, defaultThumbSize, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	thumb := imaging.PasteCenter(canvas, fitted)
	return imaging.Save(thumb, outputPath, imaging.JPEGQuality(85))
}

func (g *Generator) generateWithExternal(ctx context.Context, inputPath, outputPath string) error {
	if g.magickPath != "" {
		return runCommand(ctx, g.magickPath,
			inputPath,
			"-auto-orient",
			"-thumbnail", "512x512",
			"-background", "white",
			"-alpha", "remove",
			"-alpha", "off",
			"-gravity", "center",
			"-extent", "512x512",
			outputPath,
		)
	}
	if g.convertPath != "" {
		return runCommand(ctx, g.convertPath,
			inputPath,
			"-auto-orient",
			"-thumbnail", "512x512",
			"-background", "white",
			"-alpha", "remove",
			"-alpha", "off",
			"-gravity", "center",
			"-extent", "512x512",
			outputPath,
		)
	}
	return errors.New("ImageMagick not found (expected magick or convert)")
}

func (g *Generator) generateViaGhostscript(ctx context.Context, inputPath, outputPath string) error {
	if g.gsPath == "" {
		return errors.New("Ghostscript not found (expected gs)")
	}
	tmp := outputPath + ".tmp.png"
	defer os.Remove(tmp)

	if err := runCommand(ctx, g.gsPath,
		"-dSAFER",
		"-dBATCH",
		"-dNOPAUSE",
		"-sDEVICE=pngalpha",
		"-r144",
		"-sOutputFile="+tmp,
		inputPath,
	); err != nil {
		return err
	}
	return g.generateRasterThumbnail(tmp, outputPath)
}

func lookupPath(name string) string {
	path, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	return path
}

func runCommand(ctx context.Context, command string, args ...string) error {
	cmd := exec.CommandContext(ctx, command, args...)
	output, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	msg := strings.TrimSpace(string(output))
	if msg == "" {
		return err
	}
	return fmt.Errorf("%w: %s", err, msg)
}
