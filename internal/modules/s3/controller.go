package s3

import (
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"localdrive/internal/modules/drive"
	"localdrive/internal/modules/files"
)

type Controller struct {
	svc *Service
}

func NewController(svc *Service) *Controller {
	return &Controller{svc: svc}
}

func (c *Controller) AdminStatus(ctx *gin.Context) {
	ctx.JSON(http.StatusOK, c.svc.Status())
}

func (c *Controller) AdminToggle(ctx *gin.Context) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := ctx.ShouldBindJSON(&req); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	var err error
	if req.Enabled {
		err = c.svc.StartGateway()
	} else {
		err = c.svc.StopGateway(ctx.Request.Context())
	}
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, c.svc.Status())
}

func (c *Controller) AdminListKeys(ctx *gin.Context) {
	keys, err := c.svc.ListKeys()
	if err != nil {
		ctx.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if keys == nil {
		keys = []AccessKey{}
	}
	ctx.JSON(http.StatusOK, gin.H{"keys": keys})
}

func (c *Controller) AdminCreateKey(ctx *gin.Context) {
	var req struct {
		Label string `json:"label"`
	}
	_ = ctx.ShouldBindJSON(&req)
	created, err := c.svc.CreateKey(req.Label)
	if err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusCreated, gin.H{"key": created})
}

func (c *Controller) AdminRevokeKey(ctx *gin.Context) {
	if err := c.svc.RevokeKey(ctx.Param("id")); err != nil {
		ctx.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"revoked": true})
}

func (c *Controller) ListBuckets(ctx *gin.Context) {
	drives, err := c.svc.ListBuckets()
	if err != nil {
		writeS3Error(ctx, http.StatusInternalServerError, "InternalError", err.Error())
		return
	}
	buckets := make([]xmlBucket, 0, len(drives))
	for _, d := range drives {
		buckets = append(buckets, xmlBucket{
			Name:         d.Name,
			CreationDate: d.CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	writeS3XML(ctx, http.StatusOK, xmlListBucketsResult{
		Xmlns:   s3XMLNS,
		Owner:   xmlOwner{ID: "teledrive", DisplayName: "teledrive"},
		Buckets: buckets,
	})
}

func (c *Controller) HandleBucket(ctx *gin.Context) {
	bucket := ctx.Param("bucket")
	switch ctx.Request.Method {
	case http.MethodPut:
		if _, err := c.svc.CreateBucket(ctx.Request.Context(), bucket); err != nil {
			writeS3Error(ctx, http.StatusBadRequest, "InvalidBucketName", err.Error())
			return
		}
		ctx.Header("Location", "/"+bucket)
		ctx.Status(http.StatusOK)
	case http.MethodHead:
		if _, err := c.svc.GetBucket(bucket); err != nil {
			ctx.Status(http.StatusNotFound)
			return
		}
		ctx.Status(http.StatusOK)
	case http.MethodGet:
		prefix := ctx.Query("prefix")
		delimiter := ctx.Query("delimiter")
		token := ctx.Query("continuation-token")
		maxKeys, _ := strconv.Atoi(ctx.Query("max-keys"))
		res, err := c.svc.ListObjectsV2(bucket, prefix, delimiter, token, maxKeys)
		if errors.Is(err, drive.ErrDriveNotFound) {
			writeS3Error(ctx, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist")
			return
		}
		if err != nil {
			writeS3Error(ctx, http.StatusInternalServerError, "InternalError", err.Error())
			return
		}
		writeS3XML(ctx, http.StatusOK, res)
	default:
		writeS3Error(ctx, http.StatusMethodNotAllowed, "MethodNotAllowed", "Unsupported method")
	}
}

func (c *Controller) HandleObject(ctx *gin.Context) {
	bucket := ctx.Param("bucket")
	key := strings.TrimPrefix(ctx.Param("key"), "/")
	if key == "" {
		c.HandleBucket(ctx)
		return
	}

	q := ctx.Request.URL.Query()
	uploadID := q.Get("uploadId")
	_, hasUploads := q["uploads"]

	switch ctx.Request.Method {
	case http.MethodPost:
		if hasUploads {
			u, err := c.svc.CreateMultipartUpload(bucket, key, ctx.GetHeader("Content-Type"))
			if errors.Is(err, drive.ErrDriveNotFound) {
				writeS3Error(ctx, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist")
				return
			}
			if err != nil {
				writeS3Error(ctx, http.StatusBadRequest, "InvalidArgument", err.Error())
				return
			}
			writeS3XML(ctx, http.StatusOK, xmlInitiateMultipartUploadResult{
				Xmlns:    s3XMLNS,
				Bucket:   u.Bucket,
				Key:      u.ObjectKey,
				UploadID: u.UploadID,
			})
			return
		}
		if uploadID != "" {
			var req xmlCompleteMultipartUpload
			_ = xml.NewDecoder(ctx.Request.Body).Decode(&req)
			entry, err := c.svc.CompleteMultipartUpload(ctx.Request.Context(), uploadID, req.Parts)
			if errors.Is(err, ErrUploadNotFound) {
				writeS3Error(ctx, http.StatusNotFound, "NoSuchUpload", "The specified multipart upload does not exist")
				return
			}
			if err != nil {
				writeS3Error(ctx, http.StatusBadRequest, "InvalidPart", err.Error())
				return
			}
			writeS3XML(ctx, http.StatusOK, xmlCompleteMultipartUploadResult{
				Xmlns:    s3XMLNS,
				Location: fmt.Sprintf("/%s/%s", bucket, key),
				Bucket:   bucket,
				Key:      key,
				ETag:     fmt.Sprintf(`"%s"`, entry.Hash),
			})
			return
		}
		writeS3Error(ctx, http.StatusBadRequest, "InvalidRequest", "Unsupported POST operation")

	case http.MethodPut:
		if uploadID != "" {
			partNum, _ := strconv.Atoi(q.Get("partNumber"))
			part, err := c.svc.UploadPart(uploadID, partNum, ctx.Request.Body)
			if errors.Is(err, ErrUploadNotFound) {
				writeS3Error(ctx, http.StatusNotFound, "NoSuchUpload", "The specified multipart upload does not exist")
				return
			}
			if err != nil {
				writeS3Error(ctx, http.StatusBadRequest, "InvalidArgument", err.Error())
				return
			}
			ctx.Header("ETag", part.ETag)
			ctx.Status(http.StatusOK)
			return
		}
		entry, err := c.svc.PutObject(ctx.Request.Context(), bucket, key, ctx.GetHeader("Content-Type"), ctx.Request.Body, ctx.Request.ContentLength)
		if errors.Is(err, drive.ErrDriveNotFound) {
			writeS3Error(ctx, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist")
			return
		}
		if err != nil {
			writeS3Error(ctx, http.StatusBadRequest, "InvalidArgument", err.Error())
			return
		}
		ctx.Header("ETag", fmt.Sprintf(`"%s"`, entry.Hash))
		ctx.Status(http.StatusOK)

	case http.MethodHead:
		_, entry, err := c.svc.GetObjectMeta(bucket, key)
		if errors.Is(err, drive.ErrDriveNotFound) {
			ctx.Status(http.StatusNotFound)
			return
		}
		if errors.Is(err, files.ErrFileNotFound) {
			ctx.Status(http.StatusNotFound)
			return
		}
		if err != nil {
			ctx.Status(http.StatusInternalServerError)
			return
		}
		ctx.Header("Content-Type", entry.MimeType)
		ctx.Header("Content-Length", strconv.FormatInt(entry.Size, 10))
		ctx.Header("ETag", fmt.Sprintf(`"%s"`, entry.Hash))
		ctx.Header("Last-Modified", entry.UpdatedAt.UTC().Format(http.TimeFormat))
		ctx.Header("Accept-Ranges", "bytes")
		ctx.Status(http.StatusOK)

	case http.MethodGet:
		d, entry, err := c.svc.GetObjectMeta(bucket, key)
		if errors.Is(err, drive.ErrDriveNotFound) {
			writeS3Error(ctx, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist")
			return
		}
		if errors.Is(err, files.ErrFileNotFound) {
			writeS3Error(ctx, http.StatusNotFound, "NoSuchKey", "The specified key does not exist")
			return
		}
		if err != nil {
			writeS3Error(ctx, http.StatusInternalServerError, "InternalError", err.Error())
			return
		}
		ctx.Header("Content-Type", entry.MimeType)
		ctx.Header("ETag", fmt.Sprintf(`"%s"`, entry.Hash))
		ctx.Header("Last-Modified", entry.UpdatedAt.UTC().Format(http.TimeFormat))
		ctx.Header("Accept-Ranges", "bytes")

		rangeHeader := ctx.GetHeader("Range")
		if rangeHeader != "" && entry.Size > 0 {
			start, end, ok := files.ParseByteRange(rangeHeader, entry.Size)
			if !ok {
				ctx.Header("Content-Range", fmt.Sprintf("bytes */%d", entry.Size))
				writeS3Error(ctx, http.StatusRequestedRangeNotSatisfiable, "InvalidRange", "The requested range is not satisfiable")
				return
			}
			ctx.Header("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, entry.Size))
			ctx.Header("Content-Length", strconv.FormatInt(end-start+1, 10))
			ctx.Status(http.StatusPartialContent)
			_ = c.svc.StreamObjectRange(ctx.Request.Context(), d.ID, entry.CurrentVersionID, start, end, ctx.Writer)
			return
		}

		ctx.Header("Content-Length", strconv.FormatInt(entry.Size, 10))
		ctx.Status(http.StatusOK)
		if entry.Size > 0 {
			_ = c.svc.StreamObjectRange(ctx.Request.Context(), d.ID, entry.CurrentVersionID, 0, entry.Size-1, ctx.Writer)
		}

	case http.MethodDelete:
		if uploadID != "" {
			if err := c.svc.AbortMultipartUpload(uploadID); err != nil {
				writeS3Error(ctx, http.StatusNotFound, "NoSuchUpload", "The specified multipart upload does not exist")
				return
			}
			ctx.Status(http.StatusNoContent)
			return
		}
		if err := c.svc.DeleteObject(ctx.Request.Context(), bucket, key); err != nil {
			if errors.Is(err, drive.ErrDriveNotFound) {
				writeS3Error(ctx, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist")
				return
			}
			writeS3Error(ctx, http.StatusInternalServerError, "InternalError", err.Error())
			return
		}
		ctx.Status(http.StatusNoContent)

	default:
		writeS3Error(ctx, http.StatusMethodNotAllowed, "MethodNotAllowed", "Unsupported method")
	}
}

func writeS3XML(ctx *gin.Context, status int, payload any) {
	b, err := xml.Marshal(payload)
	if err != nil {
		ctx.Status(http.StatusInternalServerError)
		return
	}
	out := append([]byte(xml.Header), b...)
	ctx.Data(status, "application/xml", out)
}

func writeS3Error(ctx *gin.Context, status int, code, msg string) {
	writeS3XML(ctx, status, xmlError{Code: code, Message: msg})
}
