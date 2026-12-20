package executor_test

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/goover-dev/rcon-cli/internal/config"
	"github.com/goover-dev/rcon-cli/internal/executor"
	gorilla "github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
)

const ConfigLayoutJSON = `{"%s": {"address": "%s", "password": "%s", "log": "%s", "type": "%s"}}`
const ConfigLayoutYAML = "%s:\n  address: %s\n  password: %s\n  log: %s\n  type: %s"

type mockServer struct {
	ln net.Listener
}

func (m *mockServer) Addr() string { return m.ln.Addr().String() }
func (m *mockServer) Close() error { return m.ln.Close() }

func writeTestRCONPacket(w io.Writer, id, typ int32, body string) error {
	size := int32(8 + len(body) + 2)
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, size)
	_ = binary.Write(&buf, binary.LittleEndian, id)
	_ = binary.Write(&buf, binary.LittleEndian, typ)
	buf.WriteString(body)
	buf.Write([]byte{0x00, 0x00})
	_, err := w.Write(buf.Bytes())
	return err
}

func startTestRCONServer(password string) *mockServer {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				for {
					var size int32
					if err := binary.Read(c, binary.LittleEndian, &size); err != nil {
						return
					}
					payload := make([]byte, size)
					if _, err := io.ReadFull(c, payload); err != nil {
						return
					}
					id := int32(binary.LittleEndian.Uint32(payload[0:4]))
					typ := int32(binary.LittleEndian.Uint32(payload[4:8]))
					body := strings.TrimRight(string(payload[8:size-2]), "\x00")
					switch typ {
					case 3: // AUTH
						if body == password {
							_ = writeTestRCONPacket(c, id, 2, "")
						} else {
							_ = writeTestRCONPacket(c, -1, 2, "")
						}
					case 2: // EXEC
						if body == "help" {
							_ = writeTestRCONPacket(c, id, 0, "Can I help you?")
						} else {
							_ = writeTestRCONPacket(c, id, 0, "unknown command")
						}
					}
				}
			}(conn)
		}
	}()
	return &mockServer{ln: ln}
}

func startTestTelnetServer(password string) *mockServer {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = fmt.Fprint(c, "Please enter password:\r\n")
				scanner := bufio.NewScanner(c)
				if !scanner.Scan() {
					return
				}
				if strings.TrimSpace(scanner.Text()) != password {
					_, _ = fmt.Fprint(c, "Password incorrect, please try again:\r\n")
					return
				}
				_, _ = fmt.Fprint(c, "Logon successful.\r\n")
				for scanner.Scan() {
					req := strings.TrimSpace(scanner.Text())
					switch req {
					case "", "exit":
					case "help":
						_, _ = fmt.Fprintf(c, "2020-11-14T23:09:20 31220.643 INF Executing command '%s' by Telnet from %s\r\n", req, c.RemoteAddr())
						_, _ = fmt.Fprint(c, "Can I help you?\r\n")
					default:
						_, _ = fmt.Fprintf(c, "*** ERROR: unknown command '%s'\r\n", req)
					}
				}
			}(conn)
		}
	}()
	return &mockServer{ln: ln}
}

type wsMessage struct {
	Message    string `json:"Message"`
	Identifier int32  `json:"Identifier"`
	Type       string `json:"Type"`
}

const MockCommandStatusResponseTextWebRCON = `hostname: Rust Server [DOCKER]
version : 2260 secure (secure mode enabled, connected to Steam3)
map     : Procedural Map
players : 0 (500 max) (0 queued) (0 joining)
id name ping connected addr owner violation kicks`

func handlersWebRCON() http.Handler {
	server := http.NewServeMux()

	var upgrader = gorilla.Upgrader{}
	upgrader.CheckOrigin = func(r *http.Request) bool { return true }

	server.HandleFunc("/password", func(w http.ResponseWriter, r *http.Request) {
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			log.Printf("upgrade error: %v\n", err)
			return
		}

		defer ws.Close()

		var response wsMessage

		// Receive message.
		_, p, err := ws.ReadMessage()
		if err != nil {
			if !strings.Contains(err.Error(), "websocket: close 1006 (abnormal closure): unexpected EOF") {
				log.Printf("read message error: %v\n", err)
			}
			return
		}

		var message wsMessage
		if err := json.Unmarshal(p, &message); err != nil {
			log.Printf("unmarshal message error: %v\n", err)
			return
		}

		switch message.Message {
		case "status":
			response = wsMessage{
				Message:    MockCommandStatusResponseTextWebRCON,
				Identifier: message.Identifier,
				Type:       "Generic",
			}
		case "deadline":
			time.Sleep(6 * time.Second)
			response = wsMessage{
				Message:    "sleep for 6 seconds",
				Identifier: message.Identifier,
				Type:       "Generic",
			}
		default:
			response = wsMessage{
				Message:    fmt.Sprintf("Command '%s' not found", message.Message),
				Identifier: message.Identifier,
				Type:       "Warning",
			}
		}

		js, err := json.Marshal(response)
		if err != nil {
			log.Printf("marshal response error: %v\n", err)
			return
		}

		if err := ws.WriteMessage(gorilla.TextMessage, js); err != nil {
			log.Printf("write response error: %v\n", err)
			return
		}
	})

	return server
}

func TestExecute(t *testing.T) {
	serverRCON := startTestRCONServer("password")
	defer serverRCON.Close()

	serverTELNET := startTestTelnetServer("password")
	defer serverTELNET.Close()

	serverWebRCON := httptest.NewServer(handlersWebRCON())
	defer serverWebRCON.Close()

	// Test empty address.
	t.Run("empty address", func(t *testing.T) {
		w := bytes.Buffer{}

		app := executor.NewExecutor(nil, &w, "")
		defer app.Close()

		err := app.Execute(&w, &config.Session{Address: "", Password: "password"}, "help")
		assert.Error(t, err)
	})

	// Test empty password.
	t.Run("empty password", func(t *testing.T) {
		w := bytes.Buffer{}

		app := executor.NewExecutor(nil, &w, "")
		defer app.Close()

		err := app.Execute(&w, &config.Session{Address: serverRCON.Addr(), Password: ""}, "help")
		assert.Error(t, err)
	})

	// Test wrong password.
	t.Run("wrong password", func(t *testing.T) {
		w := bytes.Buffer{}

		app := executor.NewExecutor(nil, &w, "")
		defer app.Close()

		err := app.Execute(&w, &config.Session{Address: serverRCON.Addr(), Password: "wrong"}, "help")
		assert.Error(t, err)
	})

	// Test empty command.
	t.Run("empty command", func(t *testing.T) {
		w := bytes.Buffer{}

		app := executor.NewExecutor(nil, &w, "")
		defer app.Close()

		err := app.Execute(&w, &config.Session{Address: serverRCON.Addr(), Password: "password"}, "")
		assert.Error(t, err)
	})

	// Test long command.
	t.Run("long command", func(t *testing.T) {
		w := bytes.Buffer{}

		bigCommand := make([]byte, 1001)
		app := executor.NewExecutor(nil, &w, "")
		defer app.Close()

		err := app.Execute(&w, &config.Session{Address: serverRCON.Addr(), Password: "password"}, string(bigCommand))
		assert.Error(t, err)
	})

	// Positive RCON test Execute func.
	t.Run("no error rcon", func(t *testing.T) {
		w := bytes.Buffer{}

		app := executor.NewExecutor(nil, &w, "")
		defer app.Close()

		err := app.Execute(&w, &config.Session{Address: serverRCON.Addr(), Password: "password"}, "help", "unknown")
		assert.NoError(t, err)

		result := strings.TrimSuffix(w.String(), "\n")
		assert.Equal(t, "Can I help you?\n"+executor.CommandsResponseSeparator+"\nunknown command", result)
	})

	// Positive TELNET test Execute func.
	t.Run("no error telnet", func(t *testing.T) {
		w := bytes.Buffer{}

		app := executor.NewExecutor(nil, &w, "")
		defer app.Close()

		err := app.Execute(&w, &config.Session{Address: serverTELNET.Addr(), Password: "password", Type: config.ProtocolTELNET}, "help", "unknown")
		assert.NoError(t, err)

		result := strings.TrimSuffix(w.String(), "\n")
		if !strings.Contains(result, "Can I help you?\n"+executor.CommandsResponseSeparator+"\n*** ERROR: unknown command 'unknown'") {
			assert.Equal(t, "Can I help you?\n"+executor.CommandsResponseSeparator+"\n*** ERROR: unknown command 'unknown'", result)
		}
	})

	// Positive WEB RCON test Execute func.
	t.Run("no error web", func(t *testing.T) {
		w := bytes.Buffer{}

		app := executor.NewExecutor(nil, &w, "")
		defer app.Close()

		err := app.Execute(&w, &config.Session{Address: serverWebRCON.Listener.Addr().String(), Password: "password", Type: config.ProtocolWebRCON}, "status")
		assert.NoError(t, err)

		result := strings.TrimSuffix(w.String(), "\n")
		assert.Equal(t, MockCommandStatusResponseTextWebRCON, result)
	})

	// Positive test Execute func with log.
	t.Run("no error with log", func(t *testing.T) {
		w := bytes.Buffer{}

		logFileName := "tmpfile.log"
		defer os.Remove(logFileName)

		app := executor.NewExecutor(nil, &w, "")
		defer app.Close()

		err := app.Execute(&w, &config.Session{Address: serverRCON.Addr(), Password: "password", Log: logFileName}, "help")
		assert.NoError(t, err)
	})

	if run := getVar("TEST_PZ_SERVER", "false"); run == "true" {
		addr := getVar("TEST_PZ_SERVER_ADDR", "127.0.0.1:16260")
		password := getVar("TEST_PZ_SERVER_PASSWORD", "docker")

		t.Run("pz server", func(t *testing.T) {
			needle := func() string {
				n := `List of server commands :
* addalltowhitelist : Add all the current users connected with a password in the whitelist, so their account is protected.
* additem : Add an item to a player, if no username is given the item will be added to you, count is optional, use /additem \"username\" \"module.item\" count, ex : /additem \"rj\" \"Base.Axe\" count
* adduser : Use this command to add a new user in a whitelisted server, use : /adduser \"username\" \"pwd\"
* addusertowhitelist : Add the user connected with a password in the whitelist, so his account is protected, use : /addusertowhitelist \"username\"
* addvehicle : Spawn a new vehicle, use: /addvehicle \"script\" \"user or x,y,z\", ex /addvehicle \"Base.VanAmbulance\" \"rj\"
* addxp : Add experience points to a player, use : /addxp \"playername\" perkname=xp, ex /addxp \"rj\" Woodwork=2
* alarm : Sound a building alarm at the admin's position.  Must be in a room.
* banid : Ban a SteamID, use : /banid SteamID
* banuser : Ban a user, add a -ip to also ban his ip, add a -r \"reason\" to specify a reason for the ban, use : /banuser \"username\" -ip -r \"reason\", ex /banuser \"rj\" -ip -r \"spawn kill\"
* changeoption : Use this to change a server option, use : /changeoption optionName \"newValue\"
* chopper : Start the choppers (do noise on a random player)
* createhorde : Use this to spawn a horde near a player, use : /createhorde count \"username\", ex /createhorde 150 \"rj\", username is optional except from the server console.
* godmod : Set a player invincible, if no username set it make you invincible, if no value it toggle it, use : /godmode \"username\" -value, ex /godmode \"rj\" -true (could be -false)
* gunshot : Start a gunshot (do noise on a random player)
* help : Help
* invisible : Set a player invisible zombie will ignore him, if no username set it make you invisible, if no value it toggle it, use : /invisible \"username\" -value, ex /invisible \"rj\" -true (could be -false)
* kickuser : Kick a user, add a -r \"reason\" to specify a reason for the kick, use : /kickuser \"username\" -r \"reason\"
* noclip : A player with noclip won't collide on anything, if no value it toggle it, use : /noclip \"username\" -value, ex /noclip \"rj\" -true (could be -false)
* players : List the players connected
* quit : Quit the server (but save it before)
* releasesafehouse : Release a safehouse you are the owner of, use : /releasesafehouse
* reloadlua : Reload a Lua script, use : /reloadlua \"filename\"
* reloadoptions : Reload the options on the server (ServerOptions.ini) and send them to the clients
* removeuserfromwhitelist : Remove the user from the whitelist, use: /removeuserfromwhitelist \"username\"
* save : Save the current world
* sendpulse : Toggle sending server performance info to this client, use : /sendpulse
* servermsg : Use this to broadcast a message to all connected players, use : /servermsg my message !
* setaccesslevel : Use it to set new access level to a player, acces level: admin, moderator, overseer, gm, observer. use : /setaccesslevel \"username\" \"accesslevel\", ex: /setaccesslevel \"rj\" \"moderator\"
* showoptions : Show the list of current Server options with their values.
* startrain : Start rain on the server
* stoprain : Stop rain on the server
* teleport : Teleport to a player, once teleported, wait 2 seconds to show map, use : /teleport \"playername\" or /teleport \"player1\" \"player2\", ex /teleport \"rj\" or /teleport \"rj\" \"toUser\"
* teleportto : Teleport to coordinates, use: /teleportto x,y,z, ex /teleportto 100098,189980,0
* unbanid : Unban a SteamID, use : /unbanid SteamID
* unbanuser : Unban a player, use : /unbanuser \"username\"
* voiceban : Block voice from user \"username\", use : /voiceban \"username\" -value, ex /voiceban \"rj\" -true (could be -false)`

				n = strings.ReplaceAll(n, "List of server commands :", "List of server commands : ")

				return n
			}()

			w := bytes.Buffer{}

			app := executor.NewExecutor(nil, &w, "")
			defer app.Close()

			err := app.Execute(&w, &config.Session{Address: addr, Password: password}, "help")
			assert.NoError(t, err)

			result := strings.TrimSuffix(w.String(), "\n")
			assert.Equal(t, needle, result)
		})
	}

	if run := getVar("TEST_7DTD_SERVER", "false"); run == "true" {
		addr := getVar("TEST_7DTD_SERVER_ADDR", "172.22.0.2:8081")
		password := getVar("TEST_7DTD_SERVER_PASSWORD", "banana")

		t.Run("7dtd server", func(t *testing.T) {
			needle := func() string {
				n := `*** Generic Console Help ***
To get further help on a specific topic or command type (without the brackets)
    help <topic / command>

Generic notation of command parameters:
   <param name>              Required parameter
   <entityId / player name>  Possible types of parameter values
   [param name]              Optional parameter

*** List of Help Topics ***
None yet

*** List of Commands ***
 admin => Manage user permission levels
 aiddebug => Toggles AIDirector debug output.
 audio => Watch audio stats
 automove => Player auto movement
 ban => Manage ban entries
 bents => Switches block entities on/off
 BiomeParticles => Debug
 buff => Applies a buff to the local player
 buffplayer => Apply a buff to a player
 chunkcache cc => shows all loaded chunks in cache
 chunkobserver co => Place a chunk observer on a given position.
 chunkreset cr => resets the specified chunks
 commandpermission cp => Manage command permission levels
 creativemenu cm => enables/disables the creativemenu
 debuff => Removes a buff from the local player
 debuffplayer => Remove a buff from a player
 debugmenu dm => enables/disables the debugmenu ` + `
 debugshot dbs => Lets you make a screenshot that will have some generic info
on it and a custom text you can enter. Also stores a list
of your current perk levels in a CSV file next to it.
 debugweather => Dumps internal weather state to the console.
 decomgr => ` + `
 dms => Gives control over Dynamic Music functionality.
 dof => Control DOF
 enablescope es => toggle debug scope
 exhausted => Makes the player exhausted.
 exportcurrentconfigs => Exports the current game config XMLs
 exportprefab => Exports a prefab from a world area
 floatingorigin fo => ` + `
 fov => Camera field of view
 gamestage => usage: gamestage - displays the gamestage of the local player.
 getgamepref gg => Gets game preferences
 getgamestat ggs => Gets game stats
 getoptions => Gets game options
 gettime gt => Get the current game time
 gfx => Graphics commands
 givequest => usage: givequest questname
 giveself => usage: giveself itemName [qualityLevel=6] [count=1] [putInInventory=false] [spawnWithMods=true]
 giveselfxp => usage: giveselfxp 10000
 help => Help on console and specific commands
 kick => Kicks user with optional reason. "kick playername reason"
 kickall => Kicks all users with optional reason. "kickall reason"
 kill => Kill a given entity
 killall => Kill all entities
 lgo listgameobjects => List all active game objects
 lights => Debug views to optimize lights
 listents le => lists all entities
 listplayerids lpi => Lists all players with their IDs for ingame commands
 listplayers lp => lists all players
 listthreads lt => lists all threads
 loggamestate lgs => Log the current state of the game
 loglevel => Telnet/Web only: Select which types of log messages are shown
 mem => Prints memory information and unloads resources or changes garbage collector
 memcl => Prints memory information on client and calls garbage collector
 occlusion => Control OcclusionManager
 pirs => tbd
 pois => Switches distant POIs on/off
 pplist => Lists all PersistentPlayer data
 prefab => ` + `
 prefabupdater => ` + `
 profilenetwork => Writes network profiling information
 profiling => Enable Unity profiling for 300 frames
 removequest => usage: removequest questname
 repairchunkdensity rcd => check and optionally fix densities of a chunk
 saveworld sa => Saves the world manually.
 say => Sends a message to all connected clients
 ScreenEffect => Sets a screen effect
 setgamepref sg => sets a game pref
 setgamestat sgs => sets a game stat
 settargetfps => Set the target FPS the game should run at (upper limit)
 settempunit stu => Set the current temperature units.
 settime st => Set the current game time
 show => Shows custom layers of rendering.
 showalbedo albedo => enables/disables display of albedo in gBuffer
 showchunkdata sc => shows some date of the current chunk
 showClouds => Artist command to show one layer of clouds.
 showhits => Show hit entity locations
 shownexthordetime => Displays the wandering horde time
 shownormals norms => enables/disables display of normal maps in gBuffer
 showspecular spec => enables/disables display of specular values in gBuffer
 showswings => Show melee swing arc rays
 shutdown => shuts down the game
 sleeper => Show sleeper info
 smoothworldall swa => Applies some batched smoothing commands.
 sounddebug => Toggles SoundManager debug output.
 spawnairdrop => Spawns an air drop
 spawnentity se => spawns an entity
 spawnentityat sea => Spawns an entity at a give position
 spawnscouts => Spawns zombie scouts
 SpawnScreen => Display SpawnScreen
 spawnsupplycrate => Spawns a supply crate where the player is
 spawnwanderinghorde spawnwh => Spawns a wandering horde of zombies
 spectator spectatormode sm => enables/disables spectator mode
 spectrum => Force a particular lighting spectrum.
 stab => stability
 starve hungry food => Makes the player starve (optionally specify the amount of food you want to have in percent).
 switchview sv => Switch between fpv and tpv
 SystemInfo => List SystemInfo
 teleport tp => Teleport the local player
 teleportplayer tele => Teleport a given player
 thirsty water => Makes the player thirsty (optionally specify the amount of water you want to have in percent).
 traderarea => ...
 trees => Switches trees on/off
 updatelighton => Commands for UpdateLightOnAllMaterials and UpdateLightOnPlayers
 version => Get the currently running version of the game and loaded mods
 visitmap => Visit an given area of the map. Optionally run the density check on each visited chunk.
 water => Control water settings
 weather => Control weather settings
 weathersurvival => Enables/disables weather survival
 whitelist => Manage whitelist entries
 wsmats workstationmaterials => Set material counts on workstations.
 xui => Execute XUi operations
 xuireload => Access xui related functions such as reinitializing a window group, opening a window group
 zip => Control zipline settings`

				n = strings.ReplaceAll(n, "\n", "\r\n")
				n = strings.ReplaceAll(n, "some generic info\r\n", "some generic info\n")
				n = strings.ReplaceAll(n, "Also stores a list\r\n", "Also stores a list\n")

				return n
			}()

			w := bytes.Buffer{}

			app := executor.NewExecutor(nil, &w, "")
			defer app.Close()

			err := app.Execute(&w, &config.Session{Address: addr, Password: password, Type: config.ProtocolTELNET}, "help")
			assert.NoError(t, err)

			result := strings.TrimSuffix(w.String(), "\n")
			if !strings.Contains(w.String(), needle) {
				assert.Equal(t, needle, result)
			}
		})
	}

	if run := getVar("TEST_RUST_SERVER_RCON", "false"); run == "true" {
		addr := getVar("TEST_RUST_SERVER_RCON_ADDR", "127.0.0.1:28016")
		password := getVar("TEST_RUST_SERVER_RCON_PASSWORD", "docker")

		t.Run("rust server rcon", func(t *testing.T) {
			w := bytes.Buffer{}

			app := executor.NewExecutor(nil, &w, "")
			defer app.Close()

			err := app.Execute(&w, &config.Session{Address: addr, Password: password}, "status")
			assert.NoError(t, err)
			assert.NotEmpty(t, w.String())

			fmt.Println(w.String())
		})
	}

	if run := getVar("TEST_RUST_SERVER_WEB", "false"); run == "true" {
		addr := getVar("TEST_RUST_SERVER_WEB_ADDR", "127.0.0.1:28016")
		password := getVar("TEST_RUST_SERVER_WEB_PASSWORD", "docker")

		t.Run("rust server web", func(t *testing.T) {
			w := bytes.Buffer{}

			app := executor.NewExecutor(nil, &w, "")
			defer app.Close()

			err := app.Execute(&w, &config.Session{Address: addr, Password: password, Type: config.ProtocolWebRCON}, "status")
			assert.NoError(t, err)
			assert.NotEmpty(t, w.String())

			fmt.Println(w.String())
		})
	}
}

func TestInteractive(t *testing.T) {
	serverRCON := startTestRCONServer("password")
	defer serverRCON.Close()

	serverTELNET := startTestTelnetServer("password")
	defer serverTELNET.Close()

	serverWebRCON := httptest.NewServer(handlersWebRCON())
	defer serverWebRCON.Close()

	// TODO: Add results check.

	// Test wrong password.
	t.Run("wrong password", func(t *testing.T) {
		var r bytes.Buffer
		r.WriteString("\n")
		r.WriteString(executor.CommandQuit + "\n")

		w := bytes.Buffer{}

		app := executor.NewExecutor(&r, &w, "")
		defer app.Close()

		err := app.Interactive(&r, &w, &config.Session{Address: serverRCON.Addr(), Password: "fake"})
		assert.Error(t, err)
	})

	// Test long command.
	t.Run("long command", func(t *testing.T) {
		r := bytes.Buffer{}
		r.WriteString("\n")
		r.WriteString(serverRCON.Addr() + "\n")
		r.WriteString("password" + "\n")
		r.WriteString(config.ProtocolRCON + "\n")
		r.WriteString(string(make([]byte, 1001)) + "\n")
		r.WriteString("unknown command" + "\n")
		r.WriteString(executor.CommandQuit + "\n")

		w := bytes.Buffer{}

		app := executor.NewExecutor(&r, &w, "")
		defer app.Close()

		err := app.Interactive(&r, &w, &config.Session{Address: serverRCON.Addr(), Password: "password"})
		assert.EqualError(t, err, "execute: rcon: command too long")
	})

	// Test get Interactive commands RCON.
	t.Run("get commands rcon", func(t *testing.T) {
		r := bytes.Buffer{}
		r.WriteString(serverRCON.Addr() + "\n")
		r.WriteString("password" + "\n")
		r.WriteString(config.ProtocolRCON + "\n")
		r.WriteString("help" + "\n")
		r.WriteString("unknown command" + "\n")
		r.WriteString(executor.CommandQuit + "\n")

		w := bytes.Buffer{}

		app := executor.NewExecutor(&r, &w, "")
		defer app.Close()

		err := app.Interactive(&r, &w, &config.Session{})
		assert.NoError(t, err)
	})

	// Test get Interactive commands TELNET.
	t.Run("get commands telnet", func(t *testing.T) {
		r := bytes.Buffer{}
		r.WriteString(serverTELNET.Addr() + "\n")
		r.WriteString("password" + "\n")
		r.WriteString(config.ProtocolTELNET + "\n")
		r.WriteString("help" + "\n")
		r.WriteString("unknown command" + "\n")
		r.WriteString(executor.CommandQuit + "\n")

		w := bytes.Buffer{}

		app := executor.NewExecutor(&r, &w, "")
		defer app.Close()

		err := app.Interactive(&r, &w, &config.Session{})
		assert.NoError(t, err)
	})

	// Test get Interactive commands WEB RCON.
	t.Run("get commands web", func(t *testing.T) {
		r := bytes.Buffer{}
		r.WriteString(serverWebRCON.Listener.Addr().String() + "\n")
		r.WriteString("password" + "\n")
		r.WriteString(config.ProtocolWebRCON + "\n")
		r.WriteString("status" + "\n")
		r.WriteString("unknown command" + "\n")
		r.WriteString(executor.CommandQuit + "\n")

		w := bytes.Buffer{}

		app := executor.NewExecutor(&r, &w, "")
		defer app.Close()

		err := app.Interactive(&r, &w, &config.Session{})
		assert.NoError(t, err)
	})
}

func TestNewExecutor(t *testing.T) {
	serverRCON := startTestRCONServer("password")
	defer serverRCON.Close()

	// Test getting address and password from args. Config ang log are not used.
	t.Run("getting address and password from args", func(t *testing.T) {
		r := &bytes.Buffer{}
		w := &bytes.Buffer{}

		app := executor.NewExecutor(r, w, "")
		defer app.Close()

		args := os.Args[0:1]
		args = append(args, "-a="+serverRCON.Addr())
		args = append(args, "-p="+"password")
		args = append(args, "help")

		err := app.Run(args)
		assert.NoError(t, err)
	})

	// Test getting address and password from config. Log is not used.
	t.Run("getting address and password from args with log", func(t *testing.T) {
		configFileName := "rcon-test-local.yaml"
		logFileName := "rcon-test.log"
		stringBody := fmt.Sprintf(ConfigLayoutYAML, config.DefaultConfigEnv, serverRCON.Addr(), "password", logFileName, "")
		createFile(configFileName, stringBody)

		defer func() {
			os.Remove(logFileName)
			os.Remove(configFileName)
		}()

		r := &bytes.Buffer{}
		w := &bytes.Buffer{}

		app := executor.NewExecutor(r, w, "")
		defer app.Close()

		args := os.Args[0:1]
		args = append(args, "-c="+configFileName)
		args = append(args, "help")

		err := app.Run(args)
		assert.NoError(t, err)
	})

	// Test empty address and password. Log is not used.
	t.Run("empty address and password", func(t *testing.T) {
		configFileName := "rcon-test-local.yaml"
		logFileName := "rcon-test.log"
		stringBody := fmt.Sprintf(ConfigLayoutYAML, config.DefaultConfigEnv, "", "", logFileName, "")
		createFile(configFileName, stringBody)

		defer func() {
			os.Remove(logFileName)
			os.Remove(configFileName)
		}()

		r := &bytes.Buffer{}
		w := &bytes.Buffer{}

		app := executor.NewExecutor(r, w, "")
		defer app.Close()

		args := os.Args[0:1]
		// Hack to use os.Args[0] in go run
		args[0] = ""
		args = append(args, "-c="+configFileName)
		args = append(args, "help")

		err := app.Run(args)
		assert.EqualError(t, err, "cli: address is not set: to set address add -a host:port")
	})

	// Test empty password. Log is not used.
	t.Run("empty password", func(t *testing.T) {
		configFileName := "rcon-test-local.yaml"
		logFileName := "rcon-test.log"
		stringBody := fmt.Sprintf(ConfigLayoutYAML, config.DefaultConfigEnv, serverRCON.Addr(), "", logFileName, "")
		createFile(configFileName, stringBody)

		defer func() {
			os.Remove(logFileName)
			os.Remove(configFileName)
		}()

		r := &bytes.Buffer{}
		w := &bytes.Buffer{}

		app := executor.NewExecutor(r, w, "")
		defer app.Close()

		args := os.Args[0:1]
		// Hack to use os.Args[0] in go run
		args[0] = ""
		args = append(args, "-a="+serverRCON.Addr())
		args = append(args, "-c="+configFileName)
		args = append(args, "help")

		err := app.Run(args)
		assert.EqualError(t, err, "cli: password is not set: to set password add -p password")
	})

	// Positive test Interactive. Log is not used.
	t.Run("no error", func(t *testing.T) {
		r := &bytes.Buffer{}
		w := &bytes.Buffer{}

		app := executor.NewExecutor(r, w, "")
		defer app.Close()

		args := os.Args[0:1]
		args = append(args, "-a="+serverRCON.Addr())
		args = append(args, "-p="+"password")

		r.WriteString("\n")
		r.WriteString("help" + "\n")
		r.WriteString(executor.CommandQuit + "\n")

		err := app.Run(args)
		assert.NoError(t, err)
	})
}

func TestConfigValuesAndEnvVars(t *testing.T) {
	t.Run("config type timeout and skip_errors honored", func(t *testing.T) {
		cfgPath := t.TempDir() + "/rcon.yaml"
		body := `
7days:
  address: "127.0.0.1:8081"
  password: "secret"
  type: "telnet"
  timeout: "25s"
  skip_errors: true
`
		assert.NoError(t, createFile(cfgPath, body))

		var r, w bytes.Buffer
		app := executor.NewExecutor(&r, &w, "test")

		args := []string{"rcon", "-c", cfgPath, "-e", "7days", "-V"}
		assert.NoError(t, app.Run(args))

		out := w.String()
		assert.Contains(t, out, `"type": "telnet"`)
		assert.Contains(t, out, `"skip_errors": true`)
		assert.Contains(t, out, `"timeout": 25000000000`)
		assert.Contains(t, out, `"password": "***"`)
		assert.NotContains(t, out, "secret")
		assert.Contains(t, out, "Config environment: 7days")
	})

	t.Run("cli flag overrides config type", func(t *testing.T) {
		cfgPath := t.TempDir() + "/rcon.yaml"
		body := `
7days:
  address: "127.0.0.1:8081"
  password: "secret"
  type: "telnet"
`
		assert.NoError(t, createFile(cfgPath, body))

		var r, w bytes.Buffer
		app := executor.NewExecutor(&r, &w, "test")

		args := []string{"rcon", "-c", cfgPath, "-e", "7days", "-t", "web", "-V"}
		assert.NoError(t, app.Run(args))
		assert.Contains(t, w.String(), `"type": "web"`)
	})

	t.Run("env vars supply credentials without config file", func(t *testing.T) {
		t.Setenv("RCON_ADDRESS", "127.0.0.1:27015")
		t.Setenv("RCON_PASSWORD", "env-secret")
		t.Setenv("RCON_TYPE", "rcon")

		var r, w bytes.Buffer
		app := executor.NewExecutor(&r, &w, "test")

		args := []string{"rcon", "-V"}
		assert.NoError(t, app.Run(args))

		out := w.String()
		assert.Contains(t, out, `"address": "127.0.0.1:27015"`)
		assert.Contains(t, out, `"password": "***"`)
		assert.NotContains(t, out, "env-secret")
	})

	t.Run("password-file and retry flags", func(t *testing.T) {
		pwPath := t.TempDir() + "/rcon.pass"
		assert.NoError(t, createFile(pwPath, "file-secret\n"))

		var r, w, errBuf bytes.Buffer
		app := executor.NewExecutor(&r, &w, "test")
		app.SetErrorWriter(&errBuf)

		args := []string{"rcon", "-a", "127.0.0.1:27015", "--password-file", pwPath, "-r", "3", "--retry-delay", "500ms", "-V"}
		assert.NoError(t, app.Run(args))

		out := w.String()
		assert.Contains(t, out, `"password": "***"`)
		assert.NotContains(t, out, "file-secret")
		assert.Contains(t, out, `"retry": 3`)
		assert.Contains(t, out, `"retry_delay": 500000000`)
	})

	t.Run("quiet and json flags", func(t *testing.T) {
		var r, w bytes.Buffer
		app := executor.NewExecutor(&r, &w, "test")

		args := []string{"rcon", "-a", "127.0.0.1:27015", "-p", "secret", "-q", "--json", "-V"}
		assert.NoError(t, app.Run(args))

		out := w.String()
		assert.Contains(t, out, `"quiet": true`)
		assert.Contains(t, out, `"json": true`)
	})
}

// getVar returns environment variable or default value.
func getVar(key string, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}

	return fallback
}

func createFile(name, stringBody string) error {
	file, err := os.Create(name)
	if err != nil {
		return err
	}
	defer file.Close()

	_, err = file.WriteString(stringBody)

	return err
}
