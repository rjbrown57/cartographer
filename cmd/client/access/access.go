package accesscmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

var (
	webURL         string
	username       string
	password       string
	credentialName string
)

// AccessCmd manages persisted HTTP access resources.
var AccessCmd = &cobra.Command{Use: "access", Short: "manage Cartographer access resources"}

var serviceCmd = &cobra.Command{Use: "service", Short: "manage gRPC service principals"}

var serviceCreateCmd = &cobra.Command{
	Use: "create [name]", Args: cobra.ExactArgs(1), Short: "create a service principal",
	RunE: func(cmd *cobra.Command, args []string) error {
		response, err := accessRequest(http.MethodPost, "/v1/access/services", map[string]string{"name": args[0]})
		if err != nil {
			return err
		}
		return printJSON(response)
	},
}

var serviceListCmd = &cobra.Command{
	Use: "list", Short: "list service principals",
	RunE: func(cmd *cobra.Command, args []string) error {
		response, err := accessRequest(http.MethodGet, "/v1/access/services", nil)
		if err != nil {
			return err
		}
		return printJSON(response)
	},
}

var serviceDeleteCmd = &cobra.Command{
	Use: "delete [id]", Args: cobra.ExactArgs(1), Short: "delete a service principal",
	RunE: func(cmd *cobra.Command, args []string) error {
		response, err := accessRequest(http.MethodDelete, "/v1/access/services/"+args[0], nil)
		if err != nil {
			return err
		}
		return printJSON(response)
	},
}

var serviceKeyCmd = &cobra.Command{Use: "key", Short: "manage service credentials"}

var serviceKeyIssueCmd = &cobra.Command{
	Use: "issue [service-id]", Args: cobra.ExactArgs(1), Short: "issue a service credential",
	RunE: func(cmd *cobra.Command, args []string) error {
		response, err := accessRequest(http.MethodPost, "/v1/access/services/"+args[0]+"/keys", map[string]string{"name": credentialName})
		if err != nil {
			return err
		}
		return printJSON(response)
	},
}

// grantCommand manages the explicit namespace reader or writer grants as the UI.
func grantCommand(ownerType string, revoke bool) *cobra.Command {
	var namespace, role string
	name := "grant"
	if revoke {
		name = "revoke"
	}
	command := &cobra.Command{Use: name + " [" + ownerType + "-id]", Args: cobra.ExactArgs(1), Short: name + " namespace reader or writer access",
		RunE: func(cmd *cobra.Command, args []string) error {
			if role != "reader" && role != "writer" {
				return fmt.Errorf("role must be reader or writer")
			}
			ownerID := "anonymous"
			if ownerType != "anonymous" {
				ownerID = args[0]
			}
			var result []byte
			var err error
			if revoke {
				params := url.Values{"ownerType": {ownerType}, "ownerId": {ownerID}, "namespace": {namespace}, "role": {role}}
				result, err = accessRequest(http.MethodDelete, "/v1/access/grants?"+params.Encode(), nil)
			} else {
				result, err = accessRequest(http.MethodPost, "/v1/access/grants", map[string]any{"ownerType": ownerType, "ownerId": ownerID, "namespace": namespace, "role": role})
			}
			if err != nil {
				return err
			}
			return printJSON(result)
		}}
	command.Flags().StringVar(&namespace, "namespace", "", "namespace name")
	if ownerType == "anonymous" {
		command.Use = name
		command.Args = cobra.NoArgs
		role = "reader"
	} else {
		command.Flags().StringVar(&role, "role", "writer", "reader or writer (writer includes read access)")
	}
	_ = command.MarkFlagRequired("namespace")
	return command
}

// accessRequest logs into the HTTP access API and performs one request.
func accessRequest(method, path string, payload any) ([]byte, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	baseURL := strings.TrimRight(webURL, "/")
	sessionURL := baseURL + "/v1/access/session"
	loginBody, _ := json.Marshal(map[string]string{"username": username, "password": password})
	login, err := client.Post(sessionURL, "application/json", strings.NewReader(string(loginBody)))
	if err != nil {
		return nil, err
	}
	defer login.Body.Close()
	if login.StatusCode < http.StatusOK || login.StatusCode >= http.StatusMultipleChoices {
		body, _ := io.ReadAll(login.Body)
		return nil, fmt.Errorf("login failed: %s", strings.TrimSpace(string(body)))
	}

	var session *http.Cookie
	for _, cookie := range login.Cookies() {
		if cookie.Name == "cartographer_session" && cookie.Value != "" {
			session = cookie
			break
		}
	}
	if session == nil {
		return nil, fmt.Errorf("login did not return an access session")
	}
	defer func() {
		if err := logoutSession(client, sessionURL, session); err != nil {
			// A successful command may contain a show-once credential. Cleanup
			// failure must not hide it or be mistaken for an operation failure.
			fmt.Fprintln(os.Stderr, "Warning: unable to revoke CLI access session; it will expire automatically.")
		}
	}()
	// Complete the login response before issuing another HTTP request.
	if _, err := io.Copy(io.Discard, login.Body); err != nil {
		return nil, fmt.Errorf("read login response: %w", err)
	}
	login.Body.Close()

	requestBody := strings.NewReader("")
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		requestBody = strings.NewReader(string(encoded))
	}
	request, err := http.NewRequest(method, baseURL+path, requestBody)
	if err != nil {
		return nil, err
	}
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("X-Cartographer-Request", "1")
	request.AddCookie(session)
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= http.StatusBadRequest {
		return nil, fmt.Errorf("request failed: %s", strings.TrimSpace(string(body)))
	}
	return body, nil
}

// logoutSession revokes the credential issued for this command, without creating another login.
func logoutSession(client *http.Client, sessionURL string, session *http.Cookie) error {
	request, err := http.NewRequest(http.MethodDelete, sessionURL, nil)
	if err != nil {
		return err
	}
	request.Header.Set("X-Cartographer-Request", "1")
	request.AddCookie(session)
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("logout failed: HTTP %d", response.StatusCode)
	}
	return nil
}

// printJSON writes an API response without changing its wire shape.
func printJSON(body []byte) error {
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		return err
	}
	formatted, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(formatted))
	return nil
}

var namespaceCmd = &cobra.Command{Use: "namespace", Short: "manage known namespaces"}
var namespaceCreateCmd = &cobra.Command{Use: "create [name]", Args: cobra.ExactArgs(1), Short: "provision an empty namespace",
	RunE: func(cmd *cobra.Command, args []string) error {
		response, err := accessRequest(http.MethodPost, "/v1/admin/namespaces", map[string]string{"namespace": args[0]})
		if err != nil {
			return err
		}
		return printJSON(response)
	},
}
var namespaceListCmd = &cobra.Command{Use: "list", Args: cobra.NoArgs, Short: "list known namespaces",
	RunE: func(cmd *cobra.Command, args []string) error {
		response, err := accessRequest(http.MethodGet, "/v1/get/namespaces", nil)
		if err != nil {
			return err
		}
		return printJSON(response)
	},
}

func init() {
	AccessCmd.PersistentFlags().StringVar(&webURL, "web-url", "http://127.0.0.1:8081", "Cartographer HTTP URL")
	AccessCmd.PersistentFlags().StringVar(&username, "username", "", "administrator username")
	AccessCmd.PersistentFlags().StringVar(&password, "password", "", "administrator password")
	serviceCmd.AddCommand(serviceCreateCmd, serviceListCmd, serviceDeleteCmd)
	serviceKeyCmd.PersistentFlags().StringVar(&credentialName, "name", "cli", "credential name")
	serviceKeyCmd.AddCommand(serviceKeyIssueCmd)
	serviceCmd.AddCommand(serviceKeyCmd)
	serviceCmd.AddCommand(grantCommand("service", false), grantCommand("service", true))
	userCmd := &cobra.Command{Use: "user", Short: "manage user namespace grants"}
	userCmd.AddCommand(grantCommand("user", false), grantCommand("user", true))
	anonymousCmd := &cobra.Command{Use: "anonymous", Short: "manage public namespace reader grants"}
	anonymousCmd.AddCommand(grantCommand("anonymous", false), grantCommand("anonymous", true))
	namespaceCmd.AddCommand(namespaceCreateCmd, namespaceListCmd)
	AccessCmd.AddCommand(serviceCmd, userCmd, anonymousCmd, namespaceCmd)
}
