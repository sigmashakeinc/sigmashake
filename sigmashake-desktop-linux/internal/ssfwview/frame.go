package ssfwview

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"strings"
	"sync"

	"sigmashake.com/ssfw/generated/ssfw"
)

const (
	tokenHexLen = 32
	tagLen      = tokenHexLen + 1
	tagSep      = "\n"
)

var (
	tokenOnce sync.Once
	tokenHex  string
)

func frameToken() string {
	tokenOnce.Do(func() {
		raw := make([]byte, tokenHexLen/2)
		if _, err := rand.Read(raw); err != nil {
			return
		}
		tokenHex = hex.EncodeToString(raw)
	})
	return tokenHex
}

func tagBody(body string) string {
	return frameToken() + tagSep + body
}

func untagBody(body string) (string, bool) {
	token := frameToken()
	if len(token) != tokenHexLen || len(body) < tagLen {
		return "", false
	}
	if body[tokenHexLen:tagLen] != tagSep {
		return "", false
	}
	if subtle.ConstantTimeCompare([]byte(body[:tokenHexLen]), []byte(token)) != 1 {
		return "", false
	}
	return body[tagLen:], true
}

const ssfwWrapperTemplate = `(function(){try{
var mh=window.webkit&&window.webkit.messageHandlers;
var h=mh&&mh.ssfw;
if(!h||typeof h.postMessage!=="function")return;
if(!Object.getOwnPropertyDescriptor(window,"sigmashakeSsfwGuard"))Object.defineProperty(window,"sigmashakeSsfwGuard",{value:Object.freeze([mh,h])});
if(Object.getOwnPropertyDescriptor(h,"postMessage"))return;
var post=h.postMessage.bind(h);
var tag="@TAG@";
Object.defineProperty(h,"postMessage",{value:function(b){return typeof b==="string"?post(tag+b):post(b);},writable:false,configurable:false});
}catch(e){}})();`

const externalWrapperTemplate = `(function(){try{
var mh=window.webkit&&window.webkit.messageHandlers;
var h=mh&&mh.external;
if(!h||typeof h.postMessage!=="function")return;
if(!Object.getOwnPropertyDescriptor(window,"sigmashakeExternalGuard"))Object.defineProperty(window,"sigmashakeExternalGuard",{value:Object.freeze([mh,h])});
if(Object.getOwnPropertyDescriptor(h,"postMessage"))return;
var post=h.postMessage.bind(h);
var tag="@TAG@";
function tagged(b){
if(typeof b!=="string"||b.length<2)return b;
var k=b.charAt(0);
if(k!=="C"&&k!=="c")return b;
var p;
try{p=JSON.parse(b.slice(1));}catch(e){return b;}
if(!p||typeof p!=="object"||!Array.isArray(p.args)||typeof p.args[0]!=="string")return b;
if(k==="C"&&p.name!=="main.App.Invoke")return b;
p.args[0]=tag+p.args[0];
return k+JSON.stringify(p);
}
Object.defineProperty(h,"postMessage",{value:function(b){return post(tagged(b));},writable:false,configurable:false});
}catch(e){}})();`

func ssfwWrapperScript() string {
	return strings.Replace(ssfwWrapperTemplate, "@TAG@", frameToken()+`\n`, 1)
}

func externalWrapperScript() string {
	return strings.Replace(externalWrapperTemplate, "@TAG@", frameToken()+`\n`, 1)
}

func wrapperScript() string {
	return ssfwWrapperScript() + "\n" + externalWrapperScript()
}

func TagInvoke(envelope string) string { return tagBody(envelope) }

func GuardInvoke(envelope string) (raw, refusal string, ok bool) {
	if untagged, ok := untagBody(envelope); ok {
		return untagged, "", true
	}
	if guardDown.Load() {
		dropOnce(surfaceInvoke, reasonGuardDown)
		return "", errorReply(peekID(envelope), ssfw.CodeDenied, guardDownMessage), false
	}
	dropOnce(surfaceInvoke, reasonFrame)
	return "", errorReply(peekID(envelope), ssfw.CodeDenied, deniedMessage), false
}
