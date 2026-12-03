package main

import (
	"encoding/json"
	"log"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

// probeCookie mirrors a Playwright storage_state cookie entry.
type probeCookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Expires  float64 `json:"expires"`
	HTTPOnly bool    `json:"httpOnly"`
	Secure   bool    `json:"secure"`
	SameSite string  `json:"sameSite"`
}

type probeState struct {
	Cookies []probeCookie `json:"cookies"`
}

const (
	probeSource = "/home/sjz/Codes/autosign/accounts/b/doubao.state.json"
	probeResult = "/tmp/probe-result.txt"
)

func main() {
	raw, err := os.ReadFile(probeSource)
	if err != nil {
		log.Fatalf("[probe] read source: %v", err)
	}
	var st probeState
	if err := json.Unmarshal(raw, &st); err != nil {
		log.Fatalf("[probe] parse source: %v", err)
	}

	sess := mygo.NewSession("probe")

	mygo.App.WhenReady(func() {
		// Seed the isolated session with the saved doubao cookies.
		seeded := 0
		for _, c := range st.Cookies {
			if !strings.Contains(c.Domain, "doubao.com") {
				continue
			}
			ck := mygo.Cookie{
				Name:     c.Name,
				Value:    c.Value,
				Domain:   strings.TrimPrefix(c.Domain, "."),
				Path:     c.Path,
				HTTPOnly: c.HTTPOnly,
				Secure:   c.Secure,
			}
			if c.Expires > 0 {
				ck.Expires = time.Unix(int64(c.Expires), 0)
			}
			if err := sess.Cookies.Set(ck); err != nil {
				log.Printf("[probe] set %s err: %v", c.Name, err)
				continue
			}
			seeded++
		}
		log.Printf("[probe] seeded %d doubao cookies into session 'probe'", seeded)

		mygo.NewWindow(mygo.WindowOptions{
			Title: "SignHub Cookie Probe",
			URL:   "https://www.doubao.com/chat/",
			Width: 1000, Height: 760,
			Page: mygo.PageOptions{Session: sess},
		})

		go func() {
			for i := 0; i < 20; i++ {
				time.Sleep(2 * time.Second)
				cs, err := sess.Cookies.List(mygo.CookieFilter{Domain: "doubao.com"})
				if err != nil {
					log.Printf("[probe] list err: %v", err)
					continue
				}
				names := make([]string, 0, len(cs))
				found := false
				httpOnlySeen := false
				for _, c := range cs {
					names = append(names, c.Name)
					if c.Name == "sessionid" || c.Name == "sessionid_ss" {
						found = true
						if c.HTTPOnly {
							httpOnlySeen = true
						}
					}
				}
				log.Printf("[probe] t=%ds count=%d names=%v", (i+1)*2, len(cs), names)
				if found {
					log.Printf("[probe] PASS: detected sessionid, httpOnly=%v", httpOnlySeen)
					_ = os.WriteFile(probeResult, []byte("PASS httpOnly="+boolStr(httpOnlySeen)+"\n"), 0o644)
					return
				}
			}
			_ = os.WriteFile(probeResult, []byte("FAIL\n"), 0o644)
			log.Println("[probe] FAIL: sessionid not detected")
		}()
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
