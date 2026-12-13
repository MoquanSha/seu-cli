package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"
	"github.com/xiaoan17/seu-cli/internal/networkportal"
)

type networkCredentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

const networkCredentialFileLimit = 16 * 1024

func displayNetworkField(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, value)
}

func networkCredentialPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", errors.New("could not resolve the user configuration directory")
	}
	return filepath.Join(dir, "seu-cli", "network-credentials.json"), nil
}

func loadNetworkCredentials() (networkCredentials, error) {
	path, err := networkCredentialPath()
	if err != nil {
		return networkCredentials{}, err
	}
	data, err := readNetworkCredentialFile(path)
	if err != nil {
		return networkCredentials{}, errors.New("could not read saved network credentials")
	}
	if len(data) > networkCredentialFileLimit {
		return networkCredentials{}, errors.New("saved network credentials exceed the size limit")
	}
	data, err = unprotectNetworkCredentials(data)
	if err != nil {
		return networkCredentials{}, errors.New("could not unlock saved network credentials")
	}
	defer clear(data)
	var credentials networkCredentials
	if json.Unmarshal(data, &credentials) != nil || credentials.Username == "" || credentials.Password == "" {
		return networkCredentials{}, errors.New("saved network credentials are invalid")
	}
	return credentials, nil
}

func saveNetworkCredentials(credentials networkCredentials) error {
	path, err := networkCredentialPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return errors.New("could not create private network configuration directory")
	}
	if err := ensureNetworkCredentialDirectory(dir); err != nil {
		return err
	}
	data, err := json.Marshal(credentials)
	if err != nil {
		return err
	}
	data, err = protectNetworkCredentials(data)
	if err != nil {
		return errors.New("could not protect network credentials")
	}
	tmp, err := os.CreateTemp(dir, "network-credentials-*.tmp")
	if err != nil {
		return errors.New("could not create network credential file")
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return errors.New("could not protect network credential file")
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return errors.New("could not save network credentials")
	}
	if err := tmp.Close(); err != nil {
		return errors.New("could not save network credentials")
	}
	return os.Rename(tmp.Name(), path)
}

func readNetworkCredentials(cmd *cobra.Command) (networkCredentials, error) {
	if !networkStdinIsTerminal() {
		return networkCredentials{}, errors.New("network login requires an interactive terminal or credentials saved with a previous login")
	}
	reader := bufio.NewReader(cmd.InOrStdin())
	fmt.Fprint(cmd.ErrOrStderr(), "校园网账号：")
	username, err := reader.ReadString('\n')
	if err != nil {
		return networkCredentials{}, errors.New("could not read campus account")
	}
	fmt.Fprint(cmd.ErrOrStderr(), "校园网密码：")
	password, err := readNetworkPassword()
	fmt.Fprintln(cmd.ErrOrStderr())
	if err != nil {
		return networkCredentials{}, errors.New("could not securely read campus password")
	}
	credentials := networkCredentials{Username: strings.TrimSpace(username), Password: string(password)}
	clear(password)
	if credentials.Username == "" || credentials.Password == "" || strings.ContainsAny(credentials.Username+credentials.Password, "\x00\r\n") {
		return networkCredentials{}, errors.New("enter a valid campus username and password")
	}
	return credentials, nil
}

func selectedNetwork(ctx context.Context, name string) (networkportal.Client, networkportal.CampusRoute, error) {
	if name == "" {
		route, err := networkportal.CurrentCampusRoute(ctx)
		if err != nil {
			return networkportal.Client{}, networkportal.CampusRoute{}, err
		}
		client, selected, err := networkportal.NewForInterface(ctx, route.Interface)
		if err == nil && selected.Source != route.Source {
			return networkportal.Client{}, networkportal.CampusRoute{}, errors.New("campus route changed during selection; specify --interface")
		}
		return client, selected, err
	}
	return networkportal.NewForInterface(ctx, name)
}

type networkLoginClient interface {
	Login(context.Context, string, string) error
	CampusOnline(context.Context) (bool, error)
	Online(context.Context) bool
}

func loginToNetwork(ctx context.Context, client networkLoginClient, credentials networkCredentials, save bool) (bool, error) {
	loginErr := client.Login(ctx, credentials.Username, credentials.Password)
	alreadyOnline := errors.Is(loginErr, networkportal.ErrAlreadyOnline)
	if loginErr != nil && !alreadyOnline {
		return false, loginErr
	}
	online, err := client.CampusOnline(ctx)
	if err != nil {
		return false, err
	}
	if !online {
		return false, errors.New("gateway accepted login but did not list the selected interface as online")
	}
	if !client.Online(ctx) {
		return false, errors.New("gateway login is verified but external connectivity is unavailable on the selected interface")
	}
	if !save || alreadyOnline {
		return false, nil
	}
	if err := saveNetworkCredentials(credentials); err != nil {
		return false, err
	}
	return true, nil
}

func addNetworkGateway(group *cobra.Command, commands *registry) {
	login := &cobra.Command{Use: "login", Short: "使用校园网账号登录网关", Args: cobra.NoArgs}
	login.Flags().String("interface", "", "指定 OS 网卡名称")
	login.Flags().Bool("prompt-credentials", false, "重新输入账号密码以更新已保存的凭据")
	commands.add(group, login, "campus_network_credentials", "write", func(cmd *cobra.Command, _ []string) (result, error) {
		name, _ := cmd.Flags().GetString("interface")
		prompt, _ := cmd.Flags().GetBool("prompt-credentials")
		client, route, err := selectedNetwork(cmd.Context(), name)
		if err != nil {
			return result{}, err
		}
		var credentials networkCredentials
		if !prompt {
			credentials, err = loadNetworkCredentials()
		}
		save := false
		if prompt || err != nil {
			credentials, err = readNetworkCredentials(cmd)
			if err != nil {
				return result{}, err
			}
			fmt.Fprint(cmd.ErrOrStderr(), "登录成功后保存校园网凭据以供后台自动重连？[y/N] ")
			answer, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
			answer = strings.ToLower(strings.TrimSpace(answer))
			save = answer == "y" || answer == "yes"
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 45*time.Second)
		defer cancel()
		saved, err := loginToNetwork(ctx, client, credentials, save)
		if err != nil {
			return result{}, err
		}
		if save && !saved {
			fmt.Fprintln(cmd.ErrOrStderr(), "网关已有会话，未验证本次输入。请注销后重新登录以更新凭据。")
		}
		return result{body: object{"state": "ok", "interface": route.Interface, "source_ipv4": route.Source.String(), "gateway_online": true, "internet": true, "credentials_saved": saved}}, nil
	})

	logout := &cobra.Command{Use: "logout", Short: "注销指定校园网网卡的网关会话", Args: cobra.NoArgs}
	logout.Flags().String("interface", "", "指定 OS 网卡名称")
	commands.add(group, logout, "none", "write", func(cmd *cobra.Command, _ []string) (result, error) {
		name, _ := cmd.Flags().GetString("interface")
		client, route, err := selectedNetwork(cmd.Context(), name)
		if err != nil {
			return result{}, err
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
		defer cancel()
		if err := client.Logout(ctx); err != nil {
			return result{}, err
		}
		online, err := client.CampusOnline(ctx)
		if err != nil {
			return result{}, err
		}
		if online {
			return result{}, errors.New("gateway accepted logout but the selected interface remains online")
		}
		return result{body: object{"state": "ok", "interface": route.Interface, "source_ipv4": route.Source.String(), "gateway_online": false}}, nil
	})

	status := &cobra.Command{Use: "status", Short: "检查网关与互联网连通性", Args: cobra.NoArgs}
	status.Flags().String("interface", "", "指定 OS 网卡名称")
	commands.add(group, status, "none", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		name, _ := cmd.Flags().GetString("interface")
		client, route, err := selectedNetwork(cmd.Context(), name)
		if err != nil {
			return result{}, err
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 20*time.Second)
		defer cancel()
		online, gwErr := client.CampusOnline(ctx)
		internet := client.Online(ctx)
		state := "offline"
		if online {
			state = "online"
		}
		body := object{"state": "ok", "interface": route.Interface, "source_ipv4": route.Source.String(), "gateway": state, "internet": internet}
		if gwErr != nil {
			body["gateway_error"] = displayNetworkField(gwErr.Error())
		}
		return result{body: body}, nil
	})

	doctor := &cobra.Command{Use: "doctor", Short: "诊断校园网路由、网关认证和外网连通性", Args: cobra.NoArgs}
	doctor.Flags().String("interface", "", "指定 OS 网卡名称")
	commands.add(group, doctor, "none", "read", func(cmd *cobra.Command, _ []string) (result, error) {
		name, _ := cmd.Flags().GetString("interface")
		client, route, err := selectedNetwork(cmd.Context(), name)
		if err != nil {
			return result{body: object{"state": "route_unverified", "message": displayNetworkField(err.Error())}}, nil
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), 20*time.Second)
		defer cancel()
		code, probeErr := client.Probe(ctx)
		online, authErr := client.CampusOnline(ctx)
		internet := client.Online(ctx)
		gateway := "offline"
		if online {
			gateway = "online"
		}
		body := object{"state": "ok", "interface": route.Interface, "source_ipv4": route.Source.String(), "portal_http_status": code, "gateway": gateway, "internet": internet}
		if probeErr != nil {
			body["portal_error"] = displayNetworkField(probeErr.Error())
		}
		if authErr != nil {
			body["gateway_error"] = displayNetworkField(authErr.Error())
		}
		return result{body: body}, nil
	})
}
