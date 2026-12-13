package middleware

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type SecretLookupFunc func(accessKeyID string) (string, error)

func S3SigV4(lookup SecretLookupFunc) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		authHeader := ctx.GetHeader("Authorization")
		if authHeader == "" {
			writeS3AuthError(ctx, http.StatusForbidden, "AccessDenied", "Missing Authorization header")
			return
		}
		if !strings.HasPrefix(authHeader, "AWS4-HMAC-SHA256 ") {
			writeS3AuthError(ctx, http.StatusForbidden, "InvalidRequest", "Unsupported Authorization scheme; AWS4-HMAC-SHA256 required")
			return
		}

		params := parseSigV4Params(strings.TrimPrefix(authHeader, "AWS4-HMAC-SHA256 "))
		credParts := strings.Split(params["Credential"], "/")
		if len(credParts) != 5 || credParts[4] != "aws4_request" {
			writeS3AuthError(ctx, http.StatusForbidden, "AuthorizationHeaderMalformed", "Malformed Credential scope")
			return
		}
		accessKeyID := credParts[0]
		dateStamp := credParts[1]
		region := credParts[2]
		service := credParts[3]

		signedHeadersRaw := params["SignedHeaders"]
		providedSig := params["Signature"]
		if signedHeadersRaw == "" || providedSig == "" {
			writeS3AuthError(ctx, http.StatusForbidden, "AuthorizationHeaderMalformed", "Missing SignedHeaders or Signature")
			return
		}

		secretKey, err := lookup(accessKeyID)
		if err != nil || secretKey == "" {
			writeS3AuthError(ctx, http.StatusForbidden, "InvalidAccessKeyId", "The AWS Access Key Id you provided does not exist or has been revoked")
			return
		}

		amzDate := ctx.GetHeader("X-Amz-Date")
		if amzDate == "" {
			writeS3AuthError(ctx, http.StatusForbidden, "AccessDenied", "Missing X-Amz-Date header")
			return
		}
		reqTime, err := time.Parse("20060102T150405Z", amzDate)
		if err != nil {
			writeS3AuthError(ctx, http.StatusForbidden, "AccessDenied", "Invalid X-Amz-Date format")
			return
		}
		if diff := time.Since(reqTime); diff > 15*time.Minute || diff < -15*time.Minute {
			writeS3AuthError(ctx, http.StatusForbidden, "RequestTimeTooSkewed", "The difference between the request time and the current time is too large")
			return
		}

		payloadHash := ctx.GetHeader("X-Amz-Content-Sha256")
		if payloadHash == "" {
			var bodyBytes []byte
			if ctx.Request.Body != nil {
				bodyBytes, _ = io.ReadAll(ctx.Request.Body)
				ctx.Request.Body = io.NopCloser(bytes.NewReader(bodyBytes))
			}
			sum := sha256.Sum256(bodyBytes)
			payloadHash = hex.EncodeToString(sum[:])
		}

		signedHeaders := strings.Split(signedHeadersRaw, ";")
		canonicalHeaders := buildCanonicalHeaders(ctx.Request, signedHeaders)
		canonicalQuery := buildCanonicalQuery(ctx.Request.URL.Query())
		canonicalURI := buildCanonicalURI(ctx.Request.URL.EscapedPath())

		canonicalRequest := strings.Join([]string{
			ctx.Request.Method,
			canonicalURI,
			canonicalQuery,
			canonicalHeaders,
			signedHeadersRaw,
			payloadHash,
		}, "\n")

		crHash := sha256.Sum256([]byte(canonicalRequest))
		scope := fmt.Sprintf("%s/%s/%s/aws4_request", dateStamp, region, service)
		stringToSign := strings.Join([]string{
			"AWS4-HMAC-SHA256",
			amzDate,
			scope,
			hex.EncodeToString(crHash[:]),
		}, "\n")

		signingKey := deriveSigningKey(secretKey, dateStamp, region, service)
		expectedSig := hex.EncodeToString(hmacSHA256(signingKey, []byte(stringToSign)))

		if !hmac.Equal([]byte(strings.ToLower(providedSig)), []byte(expectedSig)) {
			writeS3AuthError(ctx, http.StatusForbidden, "SignatureDoesNotMatch", "The request signature we calculated does not match the signature you provided")
			return
		}

		ctx.Set("s3AccessKeyId", accessKeyID)
		ctx.Next()
	}
}

func SignRequestSigV4(req *http.Request, accessKey, secretKey, region, service string, payload []byte, now time.Time) {
	amzDate := now.UTC().Format("20060102T150405Z")
	dateStamp := now.UTC().Format("20060102")
	sum := sha256.Sum256(payload)
	payloadHash := hex.EncodeToString(sum[:])

	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	if req.Host == "" {
		req.Host = req.URL.Host
	}

	signedHeaders := []string{"host", "x-amz-content-sha256", "x-amz-date"}
	signedHeadersRaw := strings.Join(signedHeaders, ";")
	canonicalHeaders := buildCanonicalHeaders(req, signedHeaders)
	canonicalQuery := buildCanonicalQuery(req.URL.Query())
	canonicalURI := buildCanonicalURI(req.URL.EscapedPath())

	canonicalRequest := strings.Join([]string{
		req.Method,
		canonicalURI,
		canonicalQuery,
		canonicalHeaders,
		signedHeadersRaw,
		payloadHash,
	}, "\n")

	crHash := sha256.Sum256([]byte(canonicalRequest))
	scope := fmt.Sprintf("%s/%s/%s/aws4_request", dateStamp, region, service)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		hex.EncodeToString(crHash[:]),
	}, "\n")

	signingKey := deriveSigningKey(secretKey, dateStamp, region, service)
	sig := hex.EncodeToString(hmacSHA256(signingKey, []byte(stringToSign)))

	req.Header.Set("Authorization", fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		accessKey, scope, signedHeadersRaw, sig,
	))
}

func parseSigV4Params(raw string) map[string]string {
	out := make(map[string]string)
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		k, v, ok := strings.Cut(part, "=")
		if ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

func buildCanonicalURI(escapedPath string) string {
	if escapedPath == "" {
		return "/"
	}
	return escapedPath
}

func buildCanonicalQuery(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			parts = append(parts, awsURIEncode(k)+"="+awsURIEncode(v))
		}
	}
	return strings.Join(parts, "&")
}

func buildCanonicalHeaders(req *http.Request, signedHeaders []string) string {
	var b strings.Builder
	for _, h := range signedHeaders {
		lh := strings.ToLower(strings.TrimSpace(h))
		var val string
		if lh == "host" {
			val = req.Host
		} else {
			vals := req.Header.Values(lh)
			cleaned := make([]string, len(vals))
			for i, v := range vals {
				cleaned[i] = strings.Join(strings.Fields(strings.TrimSpace(v)), " ")
			}
			val = strings.Join(cleaned, ",")
		}
		b.WriteString(lh)
		b.WriteByte(':')
		b.WriteString(strings.TrimSpace(val))
		b.WriteByte('\n')
	}
	return b.String()
}

func deriveSigningKey(secret, dateStamp, region, service string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+secret), []byte(dateStamp))
	kRegion := hmacSHA256(kDate, []byte(region))
	kService := hmacSHA256(kRegion, []byte(service))
	return hmacSHA256(kService, []byte("aws4_request"))
}

func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil)
}

func awsURIEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			b.WriteString(fmt.Sprintf("%%%02X", c))
		}
	}
	return b.String()
}

func writeS3AuthError(ctx *gin.Context, status int, code, message string) {
	body := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>%s</Code><Message>%s</Message></Error>`, code, message)
	ctx.Data(status, "application/xml", []byte(body))
	ctx.Abort()
}
