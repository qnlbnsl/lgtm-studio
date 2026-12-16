// Package architecture checks the Architecture page's server and client parts together, on one
// computer, without Docker.
//
// Every test starts the real server in the local profile, with SQLite in a temporary folder and
// its keys in memory, and one real client that joined it. A repository of the test is a temporary
// Git checkout. The tests then call ArchitectureService over Connect as the website does.
//
// The owner decided on 2026-12-15 that no analysis starts unless a person asks for it on the
// Architecture page. The tests count the Git commands of the scanner and the rows of the job table
// to show that reading the state starts nothing.
//
// TestArchitectureShop runs by default and takes under a minute. TestArchitectureStudio scans a
// copy of the committed tree of this repository and runs only when LGTM_ARCHITECTURE_STUDIO=1.
//
// The dedicated agent is not part of these tests. The scripted stand-in of the client lists no
// tool server, so it cannot call the Architecture tools. The server's tests drive the agent's
// steps with a stand-in conversation instead.
//
// Nothing here reads or writes a folder of a real installation: the home folder of the test
// process, of the server and of the client is a temporary folder.
package architecture
