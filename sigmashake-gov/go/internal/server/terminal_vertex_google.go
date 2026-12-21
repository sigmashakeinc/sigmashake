package server

import "net/http"

type vertexConfig struct {
	Project         string
	Region          string
	Auth            string
	CredentialsPath string
	APIKey          string
}

var vertexUpstreamBase = func(region string) string {
	switch region {
	case "global":
		return "https://aiplatform.googleapis.com"
	case "us", "eu":
		return "https://aiplatform." + region + ".rep.googleapis.com"
	}
	return ""
}

var vertexUpstreamClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func vertexValidRegion(region string) bool {
	return region == "global" || region == "us" || region == "eu"
}

type vertexError string

func (e vertexError) Error() string { return string(e) }

const errVertexBadTarget = vertexError("the Vertex target is not valid")
