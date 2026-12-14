package files

import (
	"archive/zip"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"localdrive/internal/platform"
)

type Controller struct {
	svc *Service
}

func NewController(svc *Service) *Controller {
	return &Controller{svc: svc}
}

func (c *Controller) List(ctx *gin.Context) {
	driveID := ctx.Param("id")
	parentPath := ctx.Query("path")
	trashed := ctx.Query("trashed") == "true"
	q := ctx.Query("q")

	var list []FileEntry
	var err error
	if q != "" {
		list, err = c.svc.Search(driveID, q)
	} else {
		list, err = c.svc.List(driveID, parentPath, trashed)
	}
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if list == nil {
		list = []FileEntry{}
	}
	ctx.JSON(http.StatusOK, gin.H{"files": list})
}

func (c *Controller) CreateFolder(ctx *gin.Context) {
	driveID := ctx.Param("id")
	var req struct {
		Path string `json:"path"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	entry, err := c.svc.CreateFolder(ctx.Request.Context(), driveID, req.Path)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusCreated, gin.H{"file": entry})
}

func (c *Controller) Upload(ctx *gin.Context) {
	driveID := ctx.Param("id")
	targetPath := ctx.Query("path")
	contentType := ctx.ContentType()
	var body = ctx.Request.Body
	size := ctx.Request.ContentLength

	if strings.HasPrefix(contentType, "multipart/form-data") {
		fh, err := ctx.FormFile("file")
		if err != nil {
			ctx.JSON(http.StatusBadRequest, gin.H{"error": "missing file field"})
			return
		}
		if targetPath == "" {
			folder := strings.Trim(ctx.PostForm("parentPath"), "/")
			relPath := strings.Trim(strings.ReplaceAll(ctx.PostForm("relativePath"), `\`, "/"), "/")
			namePart := fh.Filename
			if relPath != "" {
				if _, err := platform.ValidateRelativePath(relPath); err == nil {
					namePart = relPath
				}
			}
			if folder != "" {
				targetPath = folder + "/" + namePart
			} else {
				targetPath = namePart
			}
		}
		f, err := fh.Open()
		if err != nil {
			ctx.JSON(http.StatusBadRequest, gin.H{"error": "could not read uploaded file"})
			return
		}
		defer f.Close()
		body = f
		size = fh.Size
		contentType = fh.Header.Get("Content-Type")
	}

	if targetPath == "" {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "target path is required"})
		return
	}
	entry, version, err := c.svc.Upload(ctx.Request.Context(), driveID, targetPath, contentType, body, size)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusCreated, gin.H{"file": entry, "version": version})
}

func (c *Controller) Download(ctx *gin.Context) {
	driveID := ctx.Param("id")
	fileID := ctx.Param("fileId")
	versionID := ctx.Query("versionId")

	entry, err := c.svc.GetByID(driveID, fileID)
	if err != nil {
		ctx.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	if entry.IsFolder {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "cannot download a folder"})
		return
	}
	if versionID == "" {
		versionID = entry.CurrentVersionID
	}
	ver, err := c.svc.GetVersion(driveID, versionID)
	if err != nil {
		ctx.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	filename := path.Base(entry.FullPath)
	dispType := "attachment"
	mimeType := entry.MimeType
	if ctx.Query("inline") == "1" || ctx.Query("inline") == "true" {
		dispType = "inline"
		// Allow same-origin <iframe> embedding for inline PDF/document preview
		ctx.Header("X-Frame-Options", "SAMEORIGIN")
		ctx.Header("Content-Security-Policy", "frame-ancestors 'self'")
		if (mimeType == "" || mimeType == "application/octet-stream") && strings.HasSuffix(strings.ToLower(filename), ".pdf") {
			mimeType = "application/pdf"
		}
	}
	ctx.Header("Content-Disposition", fmt.Sprintf(`%s; filename="%s"`, dispType, strings.ReplaceAll(filename, `"`, "")))
	ctx.Header("Content-Type", mimeType)
	ctx.Header("Accept-Ranges", "bytes")

	rangeHeader := ctx.GetHeader("Range")
	if rangeHeader != "" && ver.Size > 0 {
		start, end, ok := ParseByteRange(rangeHeader, ver.Size)
		if !ok {
			ctx.Header("Content-Range", fmt.Sprintf("bytes */%d", ver.Size))
			ctx.Status(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		ctx.Header("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, ver.Size))
		ctx.Header("Content-Length", strconv.FormatInt(end-start+1, 10))
		ctx.Status(http.StatusPartialContent)
		_ = c.svc.DownloadVersionRange(ctx.Request.Context(), driveID, versionID, start, end, ctx.Writer)
		return
	}

	ctx.Header("Content-Length", strconv.FormatInt(ver.Size, 10))
	ctx.Status(http.StatusOK)
	_ = c.svc.DownloadVersionRange(ctx.Request.Context(), driveID, versionID, 0, ver.Size-1, ctx.Writer)
}

func (c *Controller) DownloadFolder(ctx *gin.Context) {
	driveID := ctx.Param("id")
	folderPath := strings.Trim(strings.TrimSpace(ctx.Query("path")), "/")
	var queryPrefix string
	zipBase := "teledrive-root"
	if folderPath != "" {
		clean, err := platform.ValidateRelativePath(folderPath)
		if err != nil {
			ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		folderPath = clean
		queryPrefix = clean + "/"
		zipBase = path.Base(clean)
	}
	entries, err := c.svc.ListByPrefix(driveID, queryPrefix)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(entries) == 0 {
		ctx.JSON(http.StatusNotFound, gin.H{"error": "folder has no active files to download"})
		return
	}
	c.streamZip(ctx, driveID, zipBase+".zip", entries, folderPath)
}

func (c *Controller) DownloadZip(ctx *gin.Context) {
	driveID := ctx.Param("id")
	var req struct {
		FileIDs []string `json:"fileIds"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil || len(req.FileIDs) == 0 {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "fileIds array is required"})
		return
	}

	seen := make(map[string]bool)
	var collected []FileEntry
	for _, id := range req.FileIDs {
		entry, err := c.svc.GetByID(driveID, id)
		if err != nil || entry.Trashed {
			continue
		}
		if entry.IsFolder {
			children, err := c.svc.ListByPrefix(driveID, entry.FullPath+"/")
			if err != nil {
				continue
			}
			for _, child := range children {
				if !child.IsFolder && !child.Trashed && !seen[child.ID] {
					seen[child.ID] = true
					collected = append(collected, child)
				}
			}
		} else if !seen[entry.ID] {
			seen[entry.ID] = true
			collected = append(collected, entry)
		}
	}
	if len(collected) == 0 {
		ctx.JSON(http.StatusNotFound, gin.H{"error": "no active files found in selection"})
		return
	}
	zipName := "teledrive-selected.zip"
	if len(req.FileIDs) == 1 {
		if single, err := c.svc.GetByID(driveID, req.FileIDs[0]); err == nil && single.Name != "" {
			zipName = single.Name + ".zip"
		}
	}
	c.streamZip(ctx, driveID, zipName, collected, "")
}

func (c *Controller) streamZip(ctx *gin.Context, driveID, zipFilename string, entries []FileEntry, stripPrefix string) {
	safeZip := strings.ReplaceAll(zipFilename, `"`, "")
	ctx.Header("Content-Type", "application/zip")
	ctx.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, safeZip))
	ctx.Status(http.StatusOK)

	zw := zip.NewWriter(ctx.Writer)
	defer zw.Close()

	usedNames := make(map[string]int)
	for _, e := range entries {
		if ctx.Request.Context().Err() != nil {
			return
		}
		if e.IsFolder || e.CurrentVersionID == "" {
			continue
		}
		arcPath := e.FullPath
		if stripPrefix != "" {
			arcPath = strings.TrimPrefix(arcPath, stripPrefix+"/")
		}
		arcPath = strings.TrimLeft(arcPath, "/")
		if arcPath == "" {
			arcPath = e.Name
		}
		if count := usedNames[arcPath]; count > 0 {
			ext := path.Ext(arcPath)
			stem := strings.TrimSuffix(arcPath, ext)
			arcPath = fmt.Sprintf("%s (%d)%s", stem, count+1, ext)
		}
		usedNames[arcPath]++

		hdr := &zip.FileHeader{
			Name:     arcPath,
			Method:   zip.Deflate,
			Modified: e.UpdatedAt,
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return
		}
		if _, err := c.svc.DownloadVersion(ctx.Request.Context(), driveID, e.CurrentVersionID, w); err != nil {
			return
		}
	}
}

func (c *Controller) Versions(ctx *gin.Context) {
	driveID := ctx.Param("id")
	fileID := ctx.Param("fileId")
	versions, err := c.svc.ListVersions(driveID, fileID)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if versions == nil {
		versions = []FileVersion{}
	}
	ctx.JSON(http.StatusOK, gin.H{"versions": versions})
}

func (c *Controller) Rename(ctx *gin.Context) {
	driveID := ctx.Param("id")
	fileID := ctx.Param("fileId")
	var req struct {
		NewPath string `json:"newPath"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	entry, err := c.svc.Rename(ctx.Request.Context(), driveID, fileID, req.NewPath)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"file": entry})
}

func (c *Controller) Trash(ctx *gin.Context) {
	driveID := ctx.Param("id")
	fileID := ctx.Param("fileId")
	entry, err := c.svc.Trash(ctx.Request.Context(), driveID, fileID)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"file": entry})
}

func (c *Controller) Restore(ctx *gin.Context) {
	driveID := ctx.Param("id")
	fileID := ctx.Param("fileId")
	entry, err := c.svc.RestoreFromTrash(ctx.Request.Context(), driveID, fileID)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"file": entry})
}

func (c *Controller) PermanentDelete(ctx *gin.Context) {
	driveID := ctx.Param("id")
	fileID := ctx.Param("fileId")
	if err := c.svc.PermanentDelete(ctx.Request.Context(), driveID, fileID); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"deleted": true})
}

func ParseByteRange(header string, size int64) (int64, int64, bool) {
	if !strings.HasPrefix(header, "bytes=") {
		return 0, 0, false
	}
	spec := strings.TrimPrefix(header, "bytes=")
	if strings.Contains(spec, ",") {
		spec = strings.SplitN(spec, ",", 2)[0]
	}
	parts := strings.SplitN(strings.TrimSpace(spec), "-", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	if parts[0] == "" {
		suffix, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || suffix <= 0 {
			return 0, 0, false
		}
		if suffix >= size {
			return 0, size - 1, true
		}
		return size - suffix, size - 1, true
	}
	start, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || start < 0 || start >= size {
		return 0, 0, false
	}
	if parts[1] == "" {
		return start, size - 1, true
	}
	end, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || end < start {
		return 0, 0, false
	}
	if end >= size {
		end = size - 1
	}
	return start, end, true
}
