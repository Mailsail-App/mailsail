// Package mailapps describes how mail apps reach this server (IMAP and SMTP
// submission) and writes that description in the forms mail apps look for
// when they set themselves up: Thunderbird's autoconfig file, Outlook's
// autodiscover answer and an Apple configuration profile.
package mailapps

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"github.com/google/uuid"
)

// Standard ports. The server may listen elsewhere (behind a port mapping);
// mail apps are told these.
const (
	PortIMAPS       = 993
	PortIMAP        = 143
	PortSubmissions = 465
	PortSubmission  = 587
)

// Socket types.
const (
	SocketTLS      = "tls"      // implicit TLS
	SocketSTARTTLS = "starttls" // plain, upgraded with STARTTLS
)

// Settings is what this server offers mail apps.
type Settings struct {
	// Host is the name mail apps connect to; its certificate must name it.
	Host string
	// Which listeners are on.
	IMAPTLS, IMAPStartTLS, SubmissionTLS, SubmissionStartTLS bool
}

// Server is one way to connect.
type Server struct {
	Protocol string `json:"protocol"` // imap or smtp
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Socket   string `json:"socket"` // tls or starttls
}

// Enabled reports whether mail apps can connect at all (IMAP is on).
func (s Settings) Enabled() bool { return s.Host != "" && (s.IMAPTLS || s.IMAPStartTLS) }

// Incoming lists the IMAP servers, implicit TLS first.
func (s Settings) Incoming() []Server {
	var out []Server
	if s.IMAPTLS {
		out = append(out, Server{"imap", s.Host, PortIMAPS, SocketTLS})
	}
	if s.IMAPStartTLS {
		out = append(out, Server{"imap", s.Host, PortIMAP, SocketSTARTTLS})
	}
	return out
}

// Outgoing lists the SMTP submission servers, implicit TLS first.
func (s Settings) Outgoing() []Server {
	var out []Server
	if s.SubmissionTLS {
		out = append(out, Server{"smtp", s.Host, PortSubmissions, SocketTLS})
	}
	if s.SubmissionStartTLS {
		out = append(out, Server{"smtp", s.Host, PortSubmission, SocketSTARTTLS})
	}
	return out
}

// DomainOf returns the domain of an email address, lower-cased; "" when it
// is not one.
func DomainOf(email string) string {
	at := strings.LastIndexByte(email, '@')
	if at <= 0 || at == len(email)-1 {
		return ""
	}
	return strings.ToLower(strings.TrimSuffix(email[at+1:], "."))
}

// Thunderbird's autoconfig format, version 1.1
// (https://wiki.mozilla.org/Thunderbird:Autoconfiguration:ConfigFileFormat).
type tbConfig struct {
	XMLName  xml.Name   `xml:"clientConfig"`
	Version  string     `xml:"version,attr"`
	Provider tbProvider `xml:"emailProvider"`
}

type tbProvider struct {
	ID          string     `xml:"id,attr"`
	Domain      string     `xml:"domain"`
	DisplayName string     `xml:"displayName"`
	ShortName   string     `xml:"displayShortName"`
	Incoming    []tbServer `xml:"incomingServer"`
	Outgoing    []tbServer `xml:"outgoingServer"`
}

type tbServer struct {
	Type     string `xml:"type,attr"`
	Hostname string `xml:"hostname"`
	Port     int    `xml:"port"`
	Socket   string `xml:"socketType"`
	Auth     string `xml:"authentication"`
	Username string `xml:"username"`
}

func tbServers(list []Server) []tbServer {
	out := make([]tbServer, len(list))
	for i, s := range list {
		sock := "SSL"
		if s.Socket == SocketSTARTTLS {
			sock = "STARTTLS"
		}
		out[i] = tbServer{Type: s.Protocol, Hostname: s.Host, Port: s.Port, Socket: sock,
			Auth: "password-cleartext", Username: "%EMAILADDRESS%"}
	}
	return out
}

// Autoconfig is Thunderbird's configuration file for a domain. The user
// name is the email address the person types in.
func (s Settings) Autoconfig(domain string) []byte {
	c := tbConfig{Version: "1.1", Provider: tbProvider{
		ID: domain, Domain: domain, DisplayName: "Mailsail (" + domain + ")", ShortName: "Mailsail",
		Incoming: tbServers(s.Incoming()), Outgoing: tbServers(s.Outgoing()),
	}}
	return marshal(c)
}

// Outlook's autodiscover ("POX", the Exchange 2006 schema), which Outlook
// and some other apps use for IMAP and SMTP accounts too.
const (
	adResponseNS = "http://schemas.microsoft.com/exchange/autodiscover/responseschema/2006"
	adOutlookNS  = "http://schemas.microsoft.com/exchange/autodiscover/outlook/responseschema/2006a"
)

type adRequest struct {
	XMLName xml.Name `xml:"Autodiscover"`
	Request struct {
		Email string `xml:"EMailAddress"`
	} `xml:"Request"`
}

// AutodiscoverEmail reads the email address from an autodiscover request.
func AutodiscoverEmail(r io.Reader) (string, error) {
	var req adRequest
	if err := xml.NewDecoder(io.LimitReader(r, 64<<10)).Decode(&req); err != nil {
		return "", err
	}
	email := strings.TrimSpace(req.Request.Email)
	if DomainOf(email) == "" {
		return "", fmt.Errorf("autodiscover: no email address")
	}
	return email, nil
}

type adResponse struct {
	XMLName  xml.Name `xml:"Autodiscover"`
	NS       string   `xml:"xmlns,attr"`
	Response struct {
		NS      string `xml:"xmlns,attr"`
		Account struct {
			Type     string       `xml:"AccountType"`
			Action   string       `xml:"Action"`
			Protocol []adProtocol `xml:"Protocol"`
		} `xml:"Account"`
	} `xml:"Response"`
}

type adProtocol struct {
	Type           string `xml:"Type"`
	Server         string `xml:"Server"`
	Port           int    `xml:"Port"`
	LoginName      string `xml:"LoginName"`
	DomainRequired string `xml:"DomainRequired"`
	SPA            string `xml:"SPA"`
	Encryption     string `xml:"Encryption"`
	AuthRequired   string `xml:"AuthRequired"`
}

// Autodiscover answers an autodiscover request for email.
func (s Settings) Autodiscover(email string) []byte {
	var r adResponse
	r.NS = adResponseNS
	r.Response.NS = adOutlookNS
	r.Response.Account.Type = "email"
	r.Response.Account.Action = "settings"
	add := func(typ string, list []Server) {
		if len(list) == 0 {
			return
		}
		sv := list[0] // Outlook takes one per protocol
		enc := "SSL"
		if sv.Socket == SocketSTARTTLS {
			enc = "TLS"
		}
		r.Response.Account.Protocol = append(r.Response.Account.Protocol, adProtocol{
			Type: typ, Server: sv.Host, Port: sv.Port, LoginName: email,
			DomainRequired: "off", SPA: "off", Encryption: enc, AuthRequired: "on",
		})
	}
	add("IMAP", s.Incoming())
	add("SMTP", s.Outgoing())
	return marshal(r)
}

func marshal(v any) []byte {
	b, err := xml.MarshalIndent(v, "", "  ")
	if err != nil {
		panic(err) // fixed structs: cannot fail
	}
	return append([]byte(xml.Header), append(b, '\n')...)
}

// Account is one mailbox to put in an Apple configuration profile.
type Account struct {
	Address     string
	DisplayName string
}

// profileNS seeds the profile's UUIDs, so installing a new profile for the
// same address replaces the old one.
var profileNS = uuid.MustParse("0b5f3c9e-6a41-4c3e-9d1a-6b2f6f1d8a77")

// AppleProfile is a configuration profile (.mobileconfig) that adds the
// accounts to Mail on iPhone, iPad and Mac. The password is not in it:
// Mail asks for it, and the person enters an app password.
func (s Settings) AppleProfile(accounts []Account) []byte {
	in, out := s.Incoming(), s.Outgoing()
	reverse := reverseDNS(s.Host)
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString(`<plist version="1.0">` + "\n<dict>\n")
	b.WriteString("<key>PayloadContent</key>\n<array>\n")
	var ids []string
	for _, a := range accounts {
		id := reverse + ".mail." + a.Address
		ids = append(ids, a.Address)
		b.WriteString("<dict>\n")
		str(&b, "EmailAccountDescription", "Mailsail – "+a.Address)
		str(&b, "EmailAccountName", a.DisplayName)
		str(&b, "EmailAccountType", "EmailTypeIMAP")
		str(&b, "EmailAddress", a.Address)
		if len(in) > 0 {
			str(&b, "IncomingMailServerAuthentication", "EmailAuthPassword")
			str(&b, "IncomingMailServerHostName", in[0].Host)
			integer(&b, "IncomingMailServerPortNumber", in[0].Port)
			boolean(&b, "IncomingMailServerUseSSL", true)
			str(&b, "IncomingMailServerUsername", a.Address)
		}
		if len(out) > 0 {
			str(&b, "OutgoingMailServerAuthentication", "EmailAuthPassword")
			str(&b, "OutgoingMailServerHostName", out[0].Host)
			integer(&b, "OutgoingMailServerPortNumber", out[0].Port)
			boolean(&b, "OutgoingMailServerUseSSL", true)
			str(&b, "OutgoingMailServerUsername", a.Address)
			boolean(&b, "OutgoingPasswordSameAsIncomingPassword", true)
		}
		str(&b, "PayloadDisplayName", a.Address)
		str(&b, "PayloadIdentifier", id)
		str(&b, "PayloadType", "com.apple.mail.managed")
		str(&b, "PayloadUUID", uuid.NewSHA1(profileNS, []byte(id)).String())
		integer(&b, "PayloadVersion", 1)
		b.WriteString("</dict>\n")
	}
	b.WriteString("</array>\n")
	top := reverse + ".mailapps." + strings.Join(ids, ",")
	str(&b, "PayloadDescription", "Adds your Mailsail mail to Mail. When asked for a password, enter an app password from Mailsail (Account, Security, App passwords).")
	str(&b, "PayloadDisplayName", "Mailsail mail")
	str(&b, "PayloadIdentifier", reverse+".mailapps")
	boolean(&b, "PayloadRemovalDisallowed", false)
	str(&b, "PayloadType", "Configuration")
	str(&b, "PayloadUUID", uuid.NewSHA1(profileNS, []byte(top)).String())
	integer(&b, "PayloadVersion", 1)
	b.WriteString("</dict>\n</plist>\n")
	return b.Bytes()
}

func reverseDNS(host string) string {
	parts := strings.Split(strings.ToLower(host), ".")
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	return strings.Join(parts, ".")
}

func str(b *bytes.Buffer, k, v string) {
	b.WriteString("<key>" + k + "</key>\n<string>")
	_ = xml.EscapeText(b, []byte(v))
	b.WriteString("</string>\n")
}

func integer(b *bytes.Buffer, k string, v int) {
	fmt.Fprintf(b, "<key>%s</key>\n<integer>%d</integer>\n", k, v)
}

func boolean(b *bytes.Buffer, k string, v bool) {
	if v {
		b.WriteString("<key>" + k + "</key>\n<true/>\n")
	} else {
		b.WriteString("<key>" + k + "</key>\n<false/>\n")
	}
}
