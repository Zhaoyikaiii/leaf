// Command desktop packages the Leaf viewer with the same index used by the CLI.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"leaf.local/app/examples"
	"leaf.local/app/internal/acp"
	"leaf.local/app/internal/leaf"
)

var indexEvents = mygo.NewEvent[leaf.IndexEvent]("leaf:index")
var commands = mygo.NewEvent[string]("leaf:command")

type settings struct {
	Recent []string   `json:"recent,omitempty"`
	Root   string     `json:"root"`
	Model  string     `json:"model,omitempty"`
	ACP    acp.Config `json:"acp,omitempty"`
}

// Only folders previously granted by a picker or launch argument can be
// reopened by name. New vaults require a native parent picker.
type Desktop struct {
	library    *leaf.Library
	agent      *Agent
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
		Title: "打开 Markdown 文件夹", ButtonLabel: "打开", Message: "选择要在 Leaf 中阅读、编辑和检索的笔记文件夹",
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
	prevRoot := d.config.Root
	dir, err := leaf.OpenFolder(d.library, path)
	if err != nil {
		return "", err
	}
	if d.agent != nil && prevRoot != "" && prevRoot != dir {
		d.agent.CloseAll()
	}
	if d.agent != nil {
		leaf.ObserveIndex(d.library, func(ev leaf.IndexEvent) {
			if w := d.agent.getWindow(); w != nil {
				_ = indexEvents.Emit(w, ev)
			}
		})
	}
	d.config.Root = dir
	recent := []string{dir}
	for _, prev := range d.config.Recent {
		if prev != dir && len(recent) < 10 {
			recent = append(recent, prev)
		}
	}
	d.config.Recent = recent
	if err := saveSettings(d.configPath, d.config); err != nil {
		log.Printf("Leaf: 无法记录已打开的文件夹: %v", err)
	}
	return dir, nil
}

func (d *Desktop) saveACPConfig(cfg acp.Config) error {
	d.opening.Lock()
	defer d.opening.Unlock()
	next := d.config
	next.ACP = cfg
	if err := saveSettings(d.configPath, next); err != nil {
		return err
	}
	d.config = next
	return nil
}

func (d *Desktop) MCPCommand() (string, error) { return os.Executable() }

func (d *Desktop) Preferences() settings {
	d.opening.Lock()
	defer d.opening.Unlock()
	config := d.config
	config.Recent = slices.Clone(config.Recent)
	return config
}

func (d *Desktop) OpenRecent(root string) (string, error) {
	d.opening.Lock()
	defer d.opening.Unlock()
	if !slices.Contains(d.config.Recent, root) {
		return "", errors.New("请通过系统选择器授权该目录")
	}
	if actual, err := filepath.EvalSymlinks(root); err != nil || actual != root {
		return "", errors.New("目录已变化，请重新选择")
	}
	return d.open(root)
}

func (d *Desktop) ChooseModel(ctx context.Context) (string, error) {
	d.opening.Lock()
	defer d.opening.Unlock()
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: mygo.CallerWindow(ctx), Directory: true, DefaultPath: d.config.Model, Title: "选择 BGE 模型文件夹"})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	model := paths[0]
	regular := func(file string) bool {
		f, err := os.Stat(filepath.Join(model, file))
		return err == nil && f.Mode().IsRegular()
	}
	if !regular("tokenizer.json") || (!regular("model.onnx") && !regular("onnx/model.onnx")) {
		return "", errors.New("需要 tokenizer.json 和 model.onnx")
	}
	next := d.config
	next.Model = model
	if err := saveSettings(d.configPath, next); err != nil {
		return "", err
	}
	d.config = next
	leaf.ConfigureModel(d.library, model)
	return model, nil
}

func (d *Desktop) CreateVault(ctx context.Context, name, template string) (string, error) {
	d.opening.Lock()
	defer d.opening.Unlock()
	if !filepath.IsLocal(name) || name == "." || strings.ContainsAny(name, "/\\") || strings.TrimSpace(name) == "" {
		return "", errors.New("请输入有效文件夹名")
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: mygo.CallerWindow(ctx), Directory: true, Title: "选择新知识库的上级文件夹"})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	root, err := initVault(paths[0], name, template)
	if err != nil {
		return "", err
	}
	return d.open(root)
}

const starterSchema = `# Leaf AI-Native Knowledge Base Schema
# Both the infinite canvas and MCP agents read this contract directly.
lint:
  enforce: false

guidelines: |
  Organize notes into semantic folders. Use [[/path/to/Note.md]] for links,
  parent for logical hierarchies, depends_on for prerequisites, and
  supersedes when a newer note replaces an older conclusion.

entities:
  - entity: moc
    description: 导航与结构大纲（嵌套列表自动提取层级关系）
    match:
      frontmatter: {key: entity, equals: moc}

properties:
  status:
    type: enum
    values: [draft, active, archived]
    default: draft

relations:
  - name: parent
    description: 逻辑上下级层级关系
    is_hierarchy: true
  - name: depends_on
    description: 前置依赖或设计前提
    acyclic: true
  - name: supersedes
    description: 标记新笔记替代旧结论

supersession_relation: supersedes

hierarchies:
  - name: folder_tree
    source: filesystem_path
  - name: moc_outline
    source: indented_list
    only_in_entities: [moc]
`

func initVault(parent, name, template string) (string, error) {
	root := filepath.Join(parent, name)
	var embedded fs.FS
	var subdir string
	switch template {
	case "workspace":
		embedded, subdir = examples.Workspace, "Workspace"
	case "research":
		embedded, subdir = examples.Research, "research"
	case "atlas":
		embedded, subdir = examples.Atlas, "Atlas"
	case "blank":
	default:
		return "", errors.New("未知模板")
	}
	if err := os.Mkdir(root, 0700); err != nil {
		return "", err
	}
	if embedded != nil {
		sample, err := fs.Sub(embedded, subdir)
		if err != nil {
			return "", err
		}
		if err := os.CopyFS(root, sample); err != nil {
			return "", err
		}
	} else {
		if err := os.WriteFile(filepath.Join(root, "schema.yaml"), []byte(starterSchema), 0600); err != nil {
			return "", err
		}
	}
	return root, nil
}

func (d *Desktop) TryAtlas() (string, error) {
	d.opening.Lock()
	defer d.opening.Unlock()
	parent := filepath.Dir(d.configPath)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return "", err
	}
	root := filepath.Join(parent, "Atlas")
	if info, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
		if _, err := initVault(parent, "Atlas", "atlas"); err != nil {
			return "", err
		}
	} else if err != nil || !info.IsDir() {
		return "", errors.New("无法打开示例目录")
	}
	return d.open(root)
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
			action("知识库…", "O", "open"),
			action("新建笔记…", "N", "new"),
			action("搜索笔记…", "K", "search"),
			action("AI 助手卡片", "J", "agent"),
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
	// A configured MCP client launches a separate stdio process. Do not
	// acquire the GUI single-instance lock or create a window in that mode.
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return err
		}
		args := []string{"mcp", "-data", filepath.Join(cache, "Leaf", "desktop")}
		return leaf.Run(append(args, os.Args[2:]...))
	}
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
	d.agent = newAgent(d)
	mygo.Bind(d.library, d, d.agent)
	app.OnQuit(func() {
		d.agent.CloseAll()
		leaf.CloseLibrary(d.library)
	})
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
		d.agent.setWindow(window)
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
