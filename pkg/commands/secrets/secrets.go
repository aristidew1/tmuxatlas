// Package secrets is the `tmuxatlas secrets` command: it adds values to the
// Secrets vault from the server itself, without the passphrase. Adding only
// needs the vault's public key, like the import of the Secrets page; reading
// a value back still needs the page and the passphrase.
package secrets

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/LosFurina/tmuxatlas/pkg/common"
	"github.com/LosFurina/tmuxatlas/pkg/paths"
	"github.com/LosFurina/tmuxatlas/pkg/secrets"
)

func openVault() (*secrets.Vault, error) {
	dataDir, err := paths.DataDir()
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	vault, err := secrets.New(secrets.Options{Dir: filepath.Join(dataDir, "secrets"), Home: home})
	if err != nil {
		return nil, err
	}
	status, err := vault.Status("")
	if err != nil {
		return nil, err
	}
	if status.Problem != "" {
		return nil, errors.New(status.Problem)
	}
	if !status.Initialized {
		return nil, errors.New("le coffre n’est pas encore créé : créez-le depuis la page Secrets")
	}
	return vault, nil
}

// actor names the Unix account in the audit log.
func actor() string {
	name := "?"
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	return "cli (" + name + ")"
}

// ensureApp creates app unless it exists.
func ensureApp(vault *secrets.Vault, app string) error {
	if _, err := vault.CreateApp(actor(), app); err != nil && !errors.Is(err, secrets.ErrAppExists) {
		return err
	}
	return nil
}

func readSource(path string) (string, error) {
	var reader io.Reader = os.Stdin
	if path != "-" {
		file, err := os.Open(path)
		if err != nil {
			return "", err
		}
		defer file.Close()
		reader = file
	}
	raw, err := io.ReadAll(io.LimitReader(reader, secrets.MaxImportBytes+1))
	if err != nil {
		return "", err
	}
	if len(raw) > secrets.MaxImportBytes {
		return "", fmt.Errorf("fichier trop long (%d Kio au plus)", secrets.MaxImportBytes>>10)
	}
	return string(raw), nil
}

func importAction(_ context.Context, c *cli.Command) error {
	app := c.String("app")
	if c.Args().Len() != 1 {
		return errors.New("indiquez un fichier .env (ou - pour l’entrée standard)")
	}
	text, err := readSource(c.Args().First())
	if err != nil {
		return err
	}
	vault, err := openVault()
	if err != nil {
		return err
	}
	if err := ensureApp(vault, app); err != nil {
		return err
	}
	result, err := vault.Import(actor(), app, text)
	if err != nil {
		return err
	}
	fmt.Printf("%s : %d variables chiffrées (%s)\n", app, len(result.Imported), strings.Join(result.Imported, ", "))
	return nil
}

func setAction(_ context.Context, c *cli.Command) error {
	app, name := c.String("app"), c.String("name")
	text, err := readSource(c.String("from-file"))
	if err != nil {
		return err
	}
	vault, err := openVault()
	if err != nil {
		return err
	}
	if err := ensureApp(vault, app); err != nil {
		return err
	}
	if _, err := vault.SetVar(actor(), app, name, text); err != nil {
		return err
	}
	fmt.Printf("%s : %s chiffrée\n", app, name)
	return nil
}

func listAction(context.Context, *cli.Command) error {
	vault, err := openVault()
	if err != nil {
		return err
	}
	apps, err := vault.Apps()
	if err != nil {
		return err
	}
	for _, app := range apps {
		names := make([]string, 0, len(app.Variables))
		for _, variable := range app.Variables {
			names = append(names, variable.Name)
		}
		fmt.Printf("%s (%d) : %s\n", app.Name, len(names), strings.Join(names, ", "))
	}
	return nil
}

func init() {
	appFlag := &cli.StringFlag{Name: "app", Usage: "application du coffre (créée si besoin)", Required: true}
	common.RegisterCommand(&cli.Command{
		Name:  "secrets",
		Usage: "Ajouter des valeurs au coffre Secrets sans la phrase de passe",
		Commands: append([]*cli.Command{
			{
				Name: "import", Usage: "Chiffrer toutes les variables d’un fichier .env", ArgsUsage: "<fichier|->",
				Flags: []cli.Flag{appFlag}, Action: importAction,
			},
			{
				Name: "set", Usage: "Chiffrer le contenu d’un fichier comme une seule valeur (clé SSH, certificat…)",
				Flags: []cli.Flag{
					appFlag,
					&cli.StringFlag{Name: "name", Usage: "nom de la variable", Required: true},
					&cli.StringFlag{Name: "from-file", Usage: "fichier (ou - pour l’entrée standard)", Required: true},
				},
				Action: setAction,
			},
			{Name: "list", Usage: "Lister les applications et les noms de variables (jamais les valeurs)", Action: listAction},
		}, githubCommands()...),
	})
}
