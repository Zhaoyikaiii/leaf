// Command desktop packages the Leaf viewer with the same index used by the CLI.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"os"
	"path/filepath"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"leaf.local/app/internal/leaf"
)

var commands = mygo.NewEvent[string]("leaf:command")

type settings struct {
	Root  string `json:"root"`
	Model string `json:"model,omitempty"`
}

// Desktop has no method taking a vault path from the webview. The user grants
// access via the system folder picker or an explicit launch argument.
type Desktop struct {
	library    *leaf.Library
	configPath string
	config     settings
	opening    sync.Mutex
}

func (d *Desktop) ChooseFolder(ctx context.Context) (string, error) {
	if !d.opening.TryLock() {
		return "", nil
	}
	defer d.opening.Unlock()
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: mygo.CallerWindow(ctx), Directory: true, DefaultPath: d.config.Root,
		Title: "打开 Markdown 文件夹", ButtonLabel: "打开", Message: "选择要在 Leaf 中浏览和检索的笔记文件夹",
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return d.open(paths[0])
}

func (d *Desktop) CopyPath(path string) error {
	return mygo.Clipboard.Write(transfer.TextData(path))
}

func (d *Desktop) open(path string) (string, error) {
	dir, err := leaf.OpenFolder(d.library, path)
	if err != nil {
		return "", err
	}
	d.config.Root = dir
	if err := saveSettings(d.configPath, d.config); err != nil {
		log.Printf("Leaf: 无法记录已打开的文件夹: %v", err)
	}
	return dir, nil
}

func saveSettings(path string, config settings) error {
	data, err := json.Marshal(config)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".desktop-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func menu() *mygo.Menu {
	action := func(label, key, name string) *mygo.MenuItem {
		return &mygo.MenuItem{Label: label, Accelerator: "CmdOrCtrl+" + key, Click: func(_ *mygo.MenuItem, w *mygo.Window) {
			if w != nil {
				_ = commands.Emit(w, name)
			}
		}}
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu},
		{Label: "文件", Submenu: []*mygo.MenuItem{
			action("打开文件夹…", "O", "open"),
			action("搜索笔记…", "K", "search"),
			mygo.Separator(), {Role: mygo.RoleClose},
		}},
		{Role: mygo.RoleEditMenu},
		{Label: "显示", Submenu: []*mygo.MenuItem{{Role: mygo.RoleToggleFullScreen}}},
		{Role: mygo.RoleWindowMenu},
	})
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	app := mygo.App
	app.SetName("Leaf")
	if !app.RequestSingleInstanceLock() {
		return nil
	}

	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	d := &Desktop{configPath: filepath.Join(config, "Leaf", "desktop.json")}
	if data, err := os.ReadFile(d.configPath); err == nil && json.Unmarshal(data, &d.config) != nil {
		d.config = settings{}
	}
	flag.StringVar(&d.config.Root, "root", d.config.Root, "Markdown folder to open")
	flag.StringVar(&d.config.Model, "model", d.config.Model, "Local BGE model directory")
	flag.Parse()
	d.library = leaf.NewLibrary(context.Background(), filepath.Join(cache, "Leaf", "desktop"), d.config.Model)
	mygo.Bind(d.library, d)
	app.OnQuit(func() { leaf.CloseLibrary(d.library) })
	var window *mygo.Window
	app.OnSecondInstance(func(_ []string, _ string) {
		if window != nil {
			if window.IsMinimized() {
				window.Restore()
			}
			window.Show()
			window.Focus()
		}
	})
	app.WhenReady(func() {
		app.SetMenu(menu())
		// Keep generation side effect free. Only a real launch restores the vault.
		var problem error
		if d.config.Root != "" {
			if root, err := filepath.Abs(d.config.Root); err == nil {
				_, problem = d.open(root)
			} else {
				problem = err
			}
		}
		window = mygo.NewWindow(mygo.WindowOptions{
			Title: "Leaf", URL: "/", StateKey: "workspace",
			Width: 1440, Height: 920, MinWidth: 880, MinHeight: 560,
			TitleBarStyle: mygo.TitleBarHidden, TitleBarHeight: 60,
			TrafficLightPosition: &mygo.Point{X: 18, Y: 24},
			BackgroundColor:      "light-dark(#fbfcfd, #16191e)",
		})
		window.Page().OnWillNavigate(func(e *mygo.NavigateEvent) {
			if e.URL != "mygo://localhost/" {
				e.PreventDefault()
			}
		})
		if problem != nil {
			go mygo.Dialog.Error("无法打开上次的笔记库", problem.Error())
		}
	})
	return app.Run()
}
