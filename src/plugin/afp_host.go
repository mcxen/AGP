package plugin

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/dop251/goja"
)

// afpHost provides the complete high-efficiency Go host.* runtime for afp1 & converted idj1 plugins.
type afpHost struct {
	client   *http.Client
	jar      http.CookieJar
	mu       sync.RWMutex
	storage  map[string]string
	settings map[string]any
	ctx      context.Context
}

func newAFPHost() *afpHost {
	jar, _ := cookiejar.New(nil)
	return &afpHost{
		jar: jar,
		client: &http.Client{
			Timeout: 20 * time.Second,
			Jar:     jar,
		},
		storage:  map[string]string{},
		settings: map[string]any{},
		ctx:      context.Background(),
	}
}

func (h *afpHost) install(vm *goja.Runtime) {
	installSandboxGlobals(vm)
	h.installWebAPIs(vm)

	hostObj := vm.NewObject()
	_ = hostObj.Set("error", func(call goja.FunctionCall) goja.Value {
		code := "E_PLUGIN"
		msg := "plugin error"
		if len(call.Arguments) >= 1 {
			code = call.Arguments[0].String()
		}
		if len(call.Arguments) >= 2 {
			msg = call.Arguments[1].String()
		}
		errObj := vm.NewGoError(fmt.Errorf("%s: %s", code, msg))
		_ = errObj.Set("code", code)
		_ = errObj.Set("message", msg)
		return errObj
	})
	_ = hostObj.Set("log", func(goja.FunctionCall) goja.Value { return goja.Undefined() })
	_ = hostObj.Set("settings", h.settings)

	// host.url
	urlObj := vm.NewObject()
	_ = urlObj.Set("resolve", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) < 2 {
			if len(call.Arguments) == 1 {
				return call.Arguments[0]
			}
			return vm.ToValue("")
		}
		base, err := url.Parse(call.Arguments[0].String())
		if err != nil {
			return call.Arguments[1]
		}
		rel, err := url.Parse(call.Arguments[1].String())
		if err != nil {
			return call.Arguments[1]
		}
		return vm.ToValue(base.ResolveReference(rel).String())
	})
	_ = hostObj.Set("url", urlObj)

	// host.http
	httpObj := vm.NewObject()
	_ = httpObj.Set("allowed", func(goja.FunctionCall) goja.Value { return vm.ToValue(true) })
	_ = httpObj.Set("request", func(call goja.FunctionCall) goja.Value {
		return h.httpRequest(vm, call)
	})
	_ = httpObj.Set("get", func(call goja.FunctionCall) goja.Value {
		return h.httpGet(vm, call)
	})
	_ = hostObj.Set("http", httpObj)

	// host.html
	htmlObj := vm.NewObject()
	_ = htmlObj.Set("parse", func(call goja.FunctionCall) goja.Value {
		raw := ""
		if len(call.Arguments) > 0 && !goja.IsUndefined(call.Arguments[0]) && !goja.IsNull(call.Arguments[0]) {
			raw = call.Arguments[0].String()
		}
		doc, err := goquery.NewDocumentFromReader(strings.NewReader(raw))
		if err != nil {
			return vm.NewObject()
		}
		return wrapSelection(vm, doc.Selection)
	})
	_ = hostObj.Set("html", htmlObj)

	// host.crypto
	cryptoObj := vm.NewObject()
	_ = cryptoObj.Set("md5", func(call goja.FunctionCall) goja.Value {
		sum := md5.Sum([]byte(argStr(call, 0)))
		return vm.ToValue(hex.EncodeToString(sum[:]))
	})
	_ = cryptoObj.Set("sha1", func(call goja.FunctionCall) goja.Value {
		sum := sha1.Sum([]byte(argStr(call, 0)))
		return vm.ToValue(hex.EncodeToString(sum[:]))
	})
	_ = cryptoObj.Set("sha256", func(call goja.FunctionCall) goja.Value {
		sum := sha256.Sum256([]byte(argStr(call, 0)))
		return vm.ToValue(hex.EncodeToString(sum[:]))
	})
	_ = cryptoObj.Set("sha512", func(call goja.FunctionCall) goja.Value {
		sum := sha512.Sum512([]byte(argStr(call, 0)))
		return vm.ToValue(hex.EncodeToString(sum[:]))
	})
	_ = cryptoObj.Set("randomHex", func(call goja.FunctionCall) goja.Value {
		n := 16
		if len(call.Arguments) > 0 {
			if v := int(call.Arguments[0].ToInteger()); v > 0 && v <= 4096 {
				n = v
			}
		}
		buf := make([]byte, n)
		_, _ = rand.Read(buf)
		return vm.ToValue(hex.EncodeToString(buf))
	})
	_ = cryptoObj.Set("hmac", func(call goja.FunctionCall) goja.Value {
		alg := strings.ToLower(argStr(call, 0))
		key := argStr(call, 1)
		data := argStr(call, 2)
		enc := strings.ToLower(argStr(call, 3))
		var fn func() hash.Hash
		switch alg {
		case "sha1":
			fn = sha1.New
		case "sha512":
			fn = sha512.New
		case "md5":
			fn = md5.New
		default:
			fn = sha256.New
		}
		mac := hmac.New(fn, []byte(key))
		mac.Write([]byte(data))
		sum := mac.Sum(nil)
		if enc == "base64" {
			return vm.ToValue(base64.StdEncoding.EncodeToString(sum))
		}
		return vm.ToValue(hex.EncodeToString(sum))
	})
	_ = cryptoObj.Set("aes", func(call goja.FunctionCall) goja.Value {
		return h.cryptoAES(vm, call)
	})
	_ = hostObj.Set("crypto", cryptoObj)

	// host.codec
	codecObj := vm.NewObject()
	_ = codecObj.Set("base64Decode", func(call goja.FunctionCall) goja.Value {
		raw := strings.TrimSpace(argStr(call, 0))
		b, err := decodeFlexibleBase64(raw)
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return vm.ToValue(string(b))
	})
	_ = codecObj.Set("base64Encode", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(base64.StdEncoding.EncodeToString([]byte(argStr(call, 0))))
	})
	_ = codecObj.Set("hexEncode", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(hex.EncodeToString([]byte(argStr(call, 0))))
	})
	_ = codecObj.Set("hexDecode", func(call goja.FunctionCall) goja.Value {
		b, err := hex.DecodeString(strings.TrimSpace(argStr(call, 0)))
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return vm.ToValue(string(b))
	})
	_ = codecObj.Set("gunzip", func(call goja.FunctionCall) goja.Value {
		raw := argStr(call, 0)
		b, err := decodeFlexibleBase64(raw)
		if err != nil {
			b = []byte(raw)
		}
		gr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			panic(vm.NewGoError(err))
		}
		defer gr.Close()
		out, err := io.ReadAll(io.LimitReader(gr, 32<<20))
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return vm.ToValue(string(out))
	})
	_ = codecObj.Set("convert", func(call goja.FunctionCall) goja.Value {
		data := argStr(call, 0)
		from := strings.ToLower(argStr(call, 1))
		to := strings.ToLower(argStr(call, 2))
		var b []byte
		var err error
		switch from {
		case "base64":
			b, err = decodeFlexibleBase64(data)
		case "hex":
			b, err = hex.DecodeString(strings.TrimSpace(data))
		default:
			b = []byte(data)
		}
		if err != nil {
			panic(vm.NewGoError(err))
		}
		switch to {
		case "base64":
			return vm.ToValue(base64.StdEncoding.EncodeToString(b))
		case "hex":
			return vm.ToValue(hex.EncodeToString(b))
		default:
			return vm.ToValue(string(b))
		}
	})
	_ = hostObj.Set("codec", codecObj)

	// host.storage
	storageObj := vm.NewObject()
	_ = storageObj.Set("get", func(call goja.FunctionCall) goja.Value {
		h.mu.RLock()
		val, ok := h.storage[argStr(call, 0)]
		h.mu.RUnlock()
		if !ok {
			return goja.Null()
		}
		return vm.ToValue(val)
	})
	_ = storageObj.Set("set", func(call goja.FunctionCall) goja.Value {
		h.mu.Lock()
		h.storage[argStr(call, 0)] = argStr(call, 1)
		h.mu.Unlock()
		return goja.Undefined()
	})
	_ = storageObj.Set("remove", func(call goja.FunctionCall) goja.Value {
		h.mu.Lock()
		delete(h.storage, argStr(call, 0))
		h.mu.Unlock()
		return goja.Undefined()
	})
	_ = hostObj.Set("storage", storageObj)

	// host.cookie
	cookieObj := vm.NewObject()
	_ = cookieObj.Set("get", func(call goja.FunctionCall) goja.Value {
		u, err := url.Parse(argStr(call, 0))
		if err != nil || h.jar == nil {
			return vm.ToValue("")
		}
		var parts []string
		for _, ck := range h.jar.Cookies(u) {
			parts = append(parts, ck.Name+"="+ck.Value)
		}
		return vm.ToValue(strings.Join(parts, "; "))
	})
	_ = cookieObj.Set("set", func(call goja.FunctionCall) goja.Value {
		u, err := url.Parse(argStr(call, 0))
		if err != nil || h.jar == nil {
			return goja.Undefined()
		}
		raw := argStr(call, 1)
		var cks []*http.Cookie
		for _, seg := range strings.Split(raw, ";") {
			k, v, ok := strings.Cut(strings.TrimSpace(seg), "=")
			if ok && k != "" {
				cks = append(cks, &http.Cookie{Name: strings.TrimSpace(k), Value: strings.TrimSpace(v)})
			}
		}
		h.jar.SetCookies(u, cks)
		return goja.Undefined()
	})
	_ = hostObj.Set("cookie", cookieObj)

	_ = vm.Set("host", hostObj)
}

func (h *afpHost) installWebAPIs(vm *goja.Runtime) {
	_ = vm.Set("btoa", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(base64.StdEncoding.EncodeToString([]byte(argStr(call, 0))))
	})
	_ = vm.Set("atob", func(call goja.FunctionCall) goja.Value {
		b, err := decodeFlexibleBase64(argStr(call, 0))
		if err != nil {
			panic(vm.NewGoError(err))
		}
		return vm.ToValue(string(b))
	})
	_ = vm.Set("fetch", func(call goja.FunctionCall) goja.Value {
		rawURL := argStr(call, 0)
		opts := vm.NewObject()
		_ = opts.Set("url", rawURL)
		if len(call.Arguments) > 1 && !goja.IsUndefined(call.Arguments[1]) && !goja.IsNull(call.Arguments[1]) {
			in := call.Arguments[1].ToObject(vm)
			for _, k := range []string{"method", "headers", "body"} {
				if v := in.Get(k); v != nil && !goja.IsUndefined(v) {
					_ = opts.Set(k, v)
				}
			}
		}
		return h.httpRequest(vm, goja.FunctionCall{Arguments: []goja.Value{opts}})
	})
	_, _ = vm.RunString(`
		if (typeof setTimeout !== 'function') {
			var setTimeout = function(fn) {
				Promise.resolve().then(function() { if (typeof fn === 'function') fn(); });
				return 1;
			};
			var clearTimeout = function() {};
		}
	`)
}

func (h *afpHost) httpGet(vm *goja.Runtime, call goja.FunctionCall) goja.Value {
	opts := vm.NewObject()
	_ = opts.Set("url", argStr(call, 0))
	_ = opts.Set("method", "GET")
	if len(call.Arguments) > 1 && !goja.IsUndefined(call.Arguments[1]) && !goja.IsNull(call.Arguments[1]) {
		in := call.Arguments[1].ToObject(vm)
		for _, k := range in.Keys() {
			_ = opts.Set(k, in.Get(k))
		}
	}
	return h.httpRequest(vm, goja.FunctionCall{Arguments: []goja.Value{opts}})
}

func (h *afpHost) httpRequest(vm *goja.Runtime, call goja.FunctionCall) goja.Value {
	promise, resolve, reject := vm.NewPromise()
	if len(call.Arguments) == 0 || goja.IsUndefined(call.Arguments[0]) || goja.IsNull(call.Arguments[0]) {
		_ = reject(vm.NewTypeError("host.http.request requires options object"))
		return vm.ToValue(promise)
	}
	opts := call.Arguments[0].ToObject(vm)
	rawURL := strings.TrimSpace(propStr(opts, "url"))
	if !IsWebURL(rawURL) {
		_ = reject(vm.NewTypeError("invalid http url: " + rawURL))
		return vm.ToValue(promise)
	}
	method := strings.ToUpper(strings.TrimSpace(propStr(opts, "method")))
	if method == "" {
		method = http.MethodGet
	}
	respType := strings.ToLower(strings.TrimSpace(propStr(opts, "responseType")))

	ctx := h.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	bodyEnc := strings.ToLower(strings.TrimSpace(propStr(opts, "bodyEncoding")))
	var bodyBytes []byte
	if bv := opts.Get("body"); bv != nil && !goja.IsUndefined(bv) && !goja.IsNull(bv) {
		if s, ok := bv.Export().(string); ok {
			switch bodyEnc {
			case "base64":
				if b, err := decodeFlexibleBase64(s); err == nil {
					bodyBytes = b
				} else {
					bodyBytes = []byte(s)
				}
			case "hex":
				if b, err := hex.DecodeString(strings.TrimSpace(s)); err == nil {
					bodyBytes = b
				} else {
					bodyBytes = []byte(s)
				}
			default:
				bodyBytes = []byte(s)
			}
		} else if b, err := json.Marshal(bv.Export()); err == nil {
			bodyBytes = b
		}
	}

	var resp *http.Response
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		var bodyReader io.Reader
		if bodyBytes != nil {
			bodyReader = bytes.NewReader(bodyBytes)
		}
		var req *http.Request
		req, err = http.NewRequestWithContext(ctx, method, rawURL, bodyReader)
		if err != nil {
			_ = reject(vm.NewGoError(err))
			return vm.ToValue(promise)
		}
		req.Header.Set("User-Agent", defaultUA)
		if hv := opts.Get("headers"); hv != nil && !goja.IsUndefined(hv) && !goja.IsNull(hv) {
			ho := hv.ToObject(vm)
			for _, k := range ho.Keys() {
				v := ho.Get(k)
				if v != nil && !goja.IsUndefined(v) && !goja.IsNull(v) {
					req.Header.Set(k, v.String())
				}
			}
		}
		resp, err = h.client.Do(req)
		if err == nil || ctx.Err() != nil {
			break
		}
		select {
		case <-time.After(time.Duration(attempt+1) * 180 * time.Millisecond):
		case <-ctx.Done():
			err = ctx.Err()
			break
		}
	}
	if err != nil {
		_ = reject(vm.NewGoError(err))
		return vm.ToValue(promise)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		_ = reject(vm.NewGoError(err))
		return vm.ToValue(promise)
	}

	hdrs := make(map[string]string, len(resp.Header))
	for k, vals := range resp.Header {
		if len(vals) > 0 {
			hdrs[strings.ToLower(k)] = strings.Join(vals, ", ")
		}
	}
	bodyText := string(data)
	var bodyVal goja.Value = vm.ToValue(bodyText)
	switch respType {
	case "json":
		var parsed any
		if json.Unmarshal(data, &parsed) == nil {
			bodyVal = vm.ToValue(parsed)
		}
	case "base64":
		bodyVal = vm.ToValue(base64.StdEncoding.EncodeToString(data))
	}

	resObj := vm.NewObject()
	_ = resObj.Set("status", resp.StatusCode)
	_ = resObj.Set("ok", resp.StatusCode >= 200 && resp.StatusCode < 300)
	_ = resObj.Set("url", resp.Request.URL.String())
	_ = resObj.Set("headers", hdrs)
	_ = resObj.Set("body", bodyVal)
	_ = resObj.Set("text", func(goja.FunctionCall) goja.Value {
		p, r, _ := vm.NewPromise()
		_ = r(vm.ToValue(bodyText))
		return vm.ToValue(p)
	})
	_ = resObj.Set("json", func(goja.FunctionCall) goja.Value {
		p, r, rj := vm.NewPromise()
		var parsed any
		if err := json.Unmarshal(data, &parsed); err != nil {
			_ = rj(vm.NewGoError(err))
		} else {
			_ = r(vm.ToValue(parsed))
		}
		return vm.ToValue(p)
	})
	_ = resolve(resObj)
	return vm.ToValue(promise)
}

func wrapSelection(vm *goja.Runtime, sel *goquery.Selection) *goja.Object {
	obj := vm.NewObject()
	selectAll := func(call goja.FunctionCall) goja.Value {
		css := argStr(call, 0)
		found := sel.Find(css)
		arr := make([]any, 0, found.Length())
		found.Each(func(_ int, s *goquery.Selection) {
			arr = append(arr, wrapSelection(vm, s))
		})
		return vm.ToValue(arr)
	}
	selectOne := func(call goja.FunctionCall) goja.Value {
		css := argStr(call, 0)
		found := sel.Find(css).First()
		if found.Length() == 0 {
			return goja.Null()
		}
		return wrapSelection(vm, found)
	}
	_ = obj.Set("select", selectAll)
	_ = obj.Set("querySelectorAll", selectAll)
	_ = obj.Set("find", selectAll)
	_ = obj.Set("selectFirst", selectOne)
	_ = obj.Set("querySelector", selectOne)
	_ = obj.Set("text", func(goja.FunctionCall) goja.Value {
		return vm.ToValue(sel.Text())
	})
	_ = obj.Set("attr", func(call goja.FunctionCall) goja.Value {
		val, ok := sel.Attr(argStr(call, 0))
		if !ok {
			return vm.ToValue("")
		}
		return vm.ToValue(val)
	})
	_ = obj.Set("html", func(goja.FunctionCall) goja.Value {
		h, _ := sel.Html()
		return vm.ToValue(h)
	})
	_ = obj.Set("outerHtml", func(goja.FunctionCall) goja.Value {
		h, _ := goquery.OuterHtml(sel)
		return vm.ToValue(h)
	})
	return obj
}

func (h *afpHost) cryptoAES(vm *goja.Runtime, call goja.FunctionCall) goja.Value {
	if len(call.Arguments) == 0 {
		return vm.ToValue("")
	}
	opts := call.Arguments[0].ToObject(vm)
	action := strings.ToLower(propStr(opts, "op"))
	if action == "" {
		action = strings.ToLower(propStr(opts, "action")) // "encrypt" or "decrypt"
	}
	mode := strings.ToLower(propStr(opts, "mode")) // "cbc", "ecb", "gcm"
	padding := strings.ToLower(propStr(opts, "padding"))
	if padding == "" {
		padding = "pkcs7"
	}
	dataStr := propStr(opts, "data")
	keyStr := propStr(opts, "key")
	ivStr := propStr(opts, "iv")
	aadStr := propStr(opts, "aad")
	inEnc := strings.ToLower(propStr(opts, "in"))
	if inEnc == "" {
		inEnc = strings.ToLower(propStr(opts, "inputEncoding"))
	}
	outEnc := strings.ToLower(propStr(opts, "out"))
	if outEnc == "" {
		outEnc = strings.ToLower(propStr(opts, "outputEncoding"))
	}

	decodeBytes := func(s, enc string) ([]byte, error) {
		switch enc {
		case "base64":
			return decodeFlexibleBase64(s)
		case "hex":
			return hex.DecodeString(strings.TrimSpace(s))
		default:
			return []byte(s), nil
		}
	}
	key, err := decodeBytes(keyStr, strings.ToLower(propStr(opts, "keyEncoding")))
	if err != nil {
		panic(vm.NewGoError(err))
	}
	iv, err := decodeBytes(ivStr, strings.ToLower(propStr(opts, "ivEncoding")))
	if err != nil {
		panic(vm.NewGoError(err))
	}
	aad, err := decodeBytes(aadStr, strings.ToLower(propStr(opts, "aadEncoding")))
	if err != nil {
		panic(vm.NewGoError(err))
	}
	data, err := decodeBytes(dataStr, inEnc)
	if err != nil {
		panic(vm.NewGoError(err))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(vm.NewGoError(err))
	}
	bs := block.BlockSize()
	var result []byte
	if mode == "gcm" {
		gcm, err := cipher.NewGCMWithNonceSize(block, len(iv))
		if err != nil {
			panic(vm.NewGoError(err))
		}
		if action == "encrypt" {
			result = gcm.Seal(nil, iv, data, aad)
		} else {
			result, err = gcm.Open(nil, iv, data, aad)
			if err != nil {
				panic(vm.NewGoError(err))
			}
		}
	} else if action == "encrypt" {
		padded := data
		if padding != "none" {
			pad := bs - len(data)%bs
			padded = append(append([]byte(nil), data...), bytes.Repeat([]byte{byte(pad)}, pad)...)
		} else if len(padded)%bs != 0 {
			panic(vm.NewGoError(fmt.Errorf("invalid aes block length %d for padding=none", len(padded))))
		}
		result = make([]byte, len(padded))
		if mode == "ecb" {
			for i := 0; i < len(padded); i += bs {
				block.Encrypt(result[i:i+bs], padded[i:i+bs])
			}
		} else {
			if len(iv) < bs {
				iv = append(iv, make([]byte, bs-len(iv))...)
			}
			cipher.NewCBCEncrypter(block, iv[:bs]).CryptBlocks(result, padded)
		}
	} else {
		if len(data) == 0 || len(data)%bs != 0 {
			panic(vm.NewGoError(fmt.Errorf("invalid aes block length %d", len(data))))
		}
		result = make([]byte, len(data))
		if mode == "ecb" {
			for i := 0; i < len(data); i += bs {
				block.Decrypt(result[i:i+bs], data[i:i+bs])
			}
		} else {
			if len(iv) < bs {
				iv = append(iv, make([]byte, bs-len(iv))...)
			}
			cipher.NewCBCDecrypter(block, iv[:bs]).CryptBlocks(result, data)
		}
		if padding != "none" {
			if pad := int(result[len(result)-1]); pad > 0 && pad <= bs && pad <= len(result) {
				result = result[:len(result)-pad]
			}
		}
	}
	switch outEnc {
	case "base64":
		return vm.ToValue(base64.StdEncoding.EncodeToString(result))
	case "hex":
		return vm.ToValue(hex.EncodeToString(result))
	default:
		return vm.ToValue(string(result))
	}
}

func decodeFlexibleBase64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	s = strings.NewReplacer("\n", "", "\r", "", " ", "", "-", "+", "_", "/").Replace(s)
	if rem := len(s) % 4; rem != 0 {
		s += strings.Repeat("=", 4-rem)
	}
	return base64.StdEncoding.DecodeString(s)
}

func argStr(call goja.FunctionCall, idx int) string {
	if idx >= len(call.Arguments) || goja.IsUndefined(call.Arguments[idx]) || goja.IsNull(call.Arguments[idx]) {
		return ""
	}
	return call.Arguments[idx].String()
}

func propStr(obj *goja.Object, key string) string {
	v := obj.Get(key)
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return ""
	}
	return v.String()
}
