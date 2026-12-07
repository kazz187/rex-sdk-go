// Status reports progress with the Program Status Protocol. Run it in a Rex
// terminal and watch the tab header and the session picker.
package main

import (
	"log"
	"os"
	"time"

	rex "github.com/kazz187/rex-sdk-go"
)

func main() {
	r := rex.NewStatusReporter(os.Stdout)
	report := func(s rex.ProgramStatus) {
		s.App = "status-example"
		if err := r.Report(s); err != nil {
			log.Fatal(err)
		}
	}

	report(rex.ProgramStatus{State: rex.StateWorking, Message: "Migrating"})
	for p := 10; p <= 100; p += 10 {
		report(rex.ProgramStatus{ID: "migration", State: rex.StateWorking, Title: "Database migration", Progress: p})
		time.Sleep(300 * time.Millisecond)
	}
	report(rex.ProgramStatus{ID: "migration", State: rex.StateDone, Title: "Database migration"})
	report(rex.ProgramStatus{ID: "migration/review", State: rex.StateBlocked, Kind: rex.KindPermission, Title: "Review", Message: "Apply the schema changes?"})
	time.Sleep(3 * time.Second)

	r.Clear("migration")
	report(rex.ProgramStatus{State: rex.StateDone, Message: "Migration applied"})
}
