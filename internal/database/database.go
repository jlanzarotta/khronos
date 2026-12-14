/*
Copyright © 2018-2026 Jeff Lanzarotta
All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

 1. Redistributions of source code must retain the above copyright notice,
    this list of conditions and the following disclaimer.

 2. Redistributions in binary form must reproduce the above copyright notice,
    this list of conditions and the following disclaimer in the documentation
    and/or other materials provided with the distribution.

 3. Neither the name of the copyright holder nor the names of its contributors
    may be used to endorse or promote products derived from this software
    without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE
ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE
LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR
CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF
SUBSTITUTE GOODS OR SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS
INTERRUPTION) HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN
CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE)
ARISING IN ANY WAY OUT OF THE USE OF THIS SOFTWARE, EVEN IF ADVISED OF THE
POSSIBILITY OF SUCH DAMAGE.
*/
package database

import (
	"compress/gzip"
	"context"
	"database/sql"
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"khronos/constants"
	"khronos/internal/models"

	"github.com/agrison/go-commons-lang/stringUtils"
	"github.com/dromara/carbon/v2"
	"github.com/fatih/color"
	"github.com/spf13/viper"
	_ "modernc.org/sqlite"
)

type Database struct {
	Filename string
	Conn     *sql.DB
	Context  context.Context
}

func New(filename string) *Database {
	// modernc.org/sqlite only understands the _pragma form. Without it foreign
	// keys stay off and 'ON DELETE CASCADE' does nothing.
	conn, err := sql.Open("sqlite", filename+"?_pragma=foreign_keys(1)")
	if err != nil {
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	db := Database{}
	db.Filename = filename
	db.Conn = conn
	db.Context = context.Background()

	// Ping the database to ensure we are connected.
	err = db.Conn.Ping()
	if err != nil {
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	return &db
}

func (db *Database) Close() {
	db.Conn.Close()
}

func (db *Database) Create() {
	// Create the entry table.
	query := "CREATE TABLE entry (uid INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT, project TEXT(128) NOT NULL, note TEXT(128), entry_datetime TEXT NOT NULL);"
	_, err := db.Conn.Exec(query)
	if err != nil {
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	// Create the property table.
	query = "CREATE TABLE property (entry_uid INTEGER NOT NULL, name TEXT(128) NOT NULL, value TEXT(128) NOT NULL, CONSTRAINT property_FK FOREIGN KEY (entry_uid) REFERENCES entry(uid) ON DELETE CASCADE);"
	_, err = db.Conn.Exec(query)
	if err != nil {
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}
}

func (db *Database) ConvertAllEntriesToUTC() {
	var s string = "SELECT e.uid, e.project, e.note, e.entry_datetime FROM entry e ORDER BY e.uid;"
	results, err := db.Conn.Query(s)
	if err != nil {
		log.Fatalf("%s: Error trying to retrieve Entry records. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	// Create a transaction.
	tx, err := db.Conn.BeginTx(db.Context, nil)
	if err != nil {
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	// Loop over all records, checking if it needs to be converted. If it does, convert it.
	for results.Next() {
		var entry models.Entry
		err = results.Scan(&entry.Uid, &entry.Project, &entry.Note, &entry.EntryDatetime)
		if err != nil {
			log.Fatalf("%s: Error trying to Scan Entries results into data structure. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}

		// Convert entry datetime to UTC.
		var utc carbon.Carbon = *carbon.Parse(entry.EntryDatetime).SetTimezone(carbon.UTC)

		// Update the record.
		_, err = tx.ExecContext(db.Context, "UPDATE entry SET entry_datetime = ? WHERE uid = ?;", utc.ToIso8601String(), entry.Uid)
		if err != nil {
			log.Fatalf("%s: Error trying to update entries records. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			tx.Rollback()
			os.Exit(1)
		}
	}

	err = tx.Commit()
	if err != nil {
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}
}

func (db *Database) InsertNewEntry(entry models.Entry) {
	tx, err := db.Conn.BeginTx(db.Context, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	result, err := tx.ExecContext(db.Context, "INSERT INTO entry (uid, project, note, entry_datetime) VALUES (?, ?, ?, ?);", nil, entry.Project, entry.Note, entry.EntryDatetime)
	if err != nil {
		rollBackError := tx.Rollback()
		if rollBackError != nil {
			log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), rollBackError.Error())
			os.Exit(1)
		}

		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	// Now that the record was inserted, get the last inserted id... in our case it it the UID.
	uid, err := result.LastInsertId()
	if err != nil {
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	// Now insert each of the properties for this entry.
	for _, v := range entry.Properties {
		_, err := tx.ExecContext(db.Context, "INSERT INTO property (entry_uid, name, value) VALUES (?, ?, ?);", uid, v.Name, v.Value)
		if err != nil {
			rollBackError := tx.Rollback()
			if rollBackError != nil {
				log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), rollBackError.Error())
				os.Exit(1)
			}

			log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}
	}

	err = tx.Commit()
	if err != nil {
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}
}

func (db *Database) GetDistinctUIDs(start carbon.Carbon, end carbon.Carbon, project string) []DistinctUID {
	results, err := db.Conn.Query(`
		SELECT DISTINCT
			e.uid, e.project, e.entry_datetime
		FROM entry e
		WHERE (e.entry_datetime BETWEEN ? AND ?) AND (? = '' OR e.project = ?)
		ORDER BY entry_datetime;
		`, start.ToIso8601String(carbon.UTC), end.ToIso8601String(carbon.UTC), project, project,
	)

	if err != nil {
		log.Fatalf("%s: Error trying to retrieve distinct uids. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	records := []DistinctUID{}
	for results.Next() {
		var distinctUID DistinctUID
		err = results.Scan(&distinctUID.Uid, &distinctUID.Project, &distinctUID.EntryDatetime)
		if err != nil {
			log.Fatalf("%s: Error trying to scan results into DistinctUID data structure. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}

		records = append(records, distinctUID)
	}

	return records
}

func (db *Database) GetProperties(entryUid int64) []Property {
	results, err := db.Conn.Query("SELECT p.name, p.value FROM property p WHERE p.entry_uid = ? ORDER BY p.rowid;", entryUid)
	if err != nil {
		log.Fatalf("%s: Error trying to retrieve Property records. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	records := []Property{}
	for results.Next() {
		var property Property
		err = results.Scan(&property.Name, &property.Value)
		if err != nil {
			log.Fatalf("%s: Error trying to Scan Property results into data structure. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}

		records = append(records, property)
	}

	return records
}

func (db *Database) GetEntries(in string) []models.Entry {
	var s string = fmt.Sprintf("SELECT e.uid, e.project, e.note, e.entry_datetime FROM entry e WHERE e.uid IN (%s) ORDER BY entry_datetime;", in)

	results, err := db.Conn.Query(s)
	if err != nil {
		log.Fatalf("%s: Error trying to retrieve Entry records. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	records := []models.Entry{}
	for results.Next() {
		var entry models.Entry
		err = results.Scan(&entry.Uid, &entry.Project, &entry.Note, &entry.EntryDatetime)
		if err != nil {
			log.Fatalf("%s: Error trying to Scan Entries results into data structure. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}

		var properties []Property = db.GetProperties(entry.Uid)
		for _, p := range properties {
			entry.AddEntryProperty(p.Name.String, p.Value.String)
		}

		records = append(records, entry)
	}

	return records
}

func (db *Database) GetEntriesForToday(start carbon.Carbon, end carbon.Carbon) []models.Entry {
	results, err := db.Conn.Query("SELECT e.uid, e.project, e.note, e.entry_datetime FROM entry e WHERE e.entry_datetime BETWEEN ? AND ? ORDER BY entry_datetime;",
		start.ToIso8601String(carbon.UTC), end.ToIso8601String(carbon.UTC))
	if err != nil {
		log.Fatalf("%s: Error trying to retrieve Entry records. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	records := []Entry{}
	for results.Next() {
		var entry Entry
		err = results.Scan(&entry.Uid, &entry.Project, &entry.Note, &entry.EntryDatetime)
		if err != nil {
			log.Fatalf("%s: Error trying to Scan Entries results into data structure. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}

		records = append(records, entry)
	}

	var entries = []models.Entry{}
	for _, e := range records {
		var entry models.Entry = models.NewEntry(e.Uid, e.Project, e.Note.String, e.EntryDatetime)
		var properties []Property = db.GetProperties(entry.Uid)
		for _, p := range properties {
			entry.AddEntryProperty(p.Name.String, p.Value.String)
		}
		entries = append(entries, entry)
	}

	return entries
}

func (db *Database) GetEntry(uid int64) models.Entry {
	var s string = fmt.Sprintf("SELECT e.uid, e.project, e.note, e.entry_datetime FROM entry e WHERE e.uid = %d ORDER BY entry_datetime;", uid)
	results, err := db.Conn.QueryContext(db.Context, s)
	if err != nil {
		log.Fatalf("%s: Error trying to retrieve Uid's Entry records. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	records := []Entry{}
	for results.Next() {
		var entry Entry
		err = results.Scan(&entry.Uid, &entry.Project, &entry.Note, &entry.EntryDatetime)
		if err != nil {
			log.Fatalf("%s: Error trying to Scan Uid's Entries results into data structure. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}

		records = append(records, entry)
	}

	results.Close()

	var entry models.Entry
	for i, e := range records {
		if i == 0 {
			entry = models.NewEntry(e.Uid, e.Project, e.Note.String, e.EntryDatetime)
			if strings.EqualFold(e.Project, constants.HELLO) {
				break
			}
		}

		var properties []Property = db.GetProperties(entry.Uid)
		for _, p := range properties {
			entry.AddEntryProperty(p.Name.String, p.Value.String)
		}
	}

	return entry
}

// GetHelloForDay returns the earliest HELLO entry recorded on the same local
// calendar day as the given time, and whether one was found.
func (db *Database) GetHelloForDay(day carbon.Carbon) (models.Entry, bool) {
	// Entries are stored in UTC, so the local day boundaries are converted to
	// UTC to keep the string comparison valid.
	var localDay *carbon.Carbon = day.Copy().SetTimezone(carbon.Local)
	var start string = localDay.Copy().StartOfDay().ToIso8601String(carbon.UTC)
	var end string = localDay.Copy().EndOfDay().ToIso8601String(carbon.UTC)

	var uid int64
	err := db.Conn.QueryRowContext(db.Context,
		"SELECT e.uid FROM entry e WHERE e.project = ? AND e.entry_datetime BETWEEN ? AND ? ORDER BY e.entry_datetime LIMIT 1;",
		constants.HELLO, start, end).Scan(&uid)
	if err == sql.ErrNoRows {
		return models.Entry{}, false
	}
	if err != nil {
		log.Fatalf("%s: Error trying to retrieve HELLO entry for the day. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	return db.GetEntry(uid), true
}

func (db *Database) GetFirstEntry() models.Entry {
	result, err := db.Conn.QueryContext(db.Context, "SELECT e.uid FROM entry e ORDER BY entry_datetime LIMIT 1;")
	if err != nil {
		log.Fatalf("%s: Error trying to retrieve first Uid. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	var firstUid int64
	result.Next()
	err = result.Scan(&firstUid)
	if err != nil {
		log.Fatalf("%s: Error trying to Scan first Uid into data structure. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	result.Close()

	// Create entry from the data from the database.
	var entry models.Entry = db.GetEntry(firstUid)

	return entry
}

func (db *Database) GetLastEntry() models.Entry {
	result, err := db.Conn.QueryContext(db.Context, "SELECT e.uid FROM entry e ORDER BY entry_datetime DESC LIMIT 1;")
	if err != nil {
		log.Fatalf("%s: Error trying to retrieve last Uid. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	var lastUid int64
	result.Next()
	err = result.Scan(&lastUid)
	if err != nil {
		return models.NewEntry(constants.UNKNOWN_UID, constants.EMPTY, constants.EMPTY, constants.EMPTY)
	}

	result.Close()

	// Create entry from the data from the database.
	var entry models.Entry = db.GetEntry(lastUid)

	return entry
}

func (db *Database) GetCountEntries() int64 {
	result, err := db.Conn.QueryContext(db.Context, "SELECT COUNT(*) FROM entry;")
	if err != nil {
		log.Fatalf("%s: Error trying to retrieve count of entries. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	var count int64
	result.Next()
	err = result.Scan(&count)
	if err != nil {
		log.Fatalf("%s: Error trying to Scan count. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	result.Close()

	return count
}

func (db *Database) GetUnpushedEntries() []models.Entry {
	results, err := db.Conn.Query("SELECT e.uid, e.project, e.note, e.entry_datetime FROM entry e JOIN property p on p.entry_uid = e.uid WHERE p.name = ? AND p.value = '' ORDER BY e.entry_datetime;", constants.PUSHED)
	if err != nil {
		log.Fatalf("%s: Error trying to retrieve Entry records. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	records := []Entry{}
	for results.Next() {
		var entry Entry
		err = results.Scan(&entry.Uid, &entry.Project, &entry.Note, &entry.EntryDatetime)
		if err != nil {
			log.Fatalf("%s: Error trying to Scan Entries results into data structure. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}

		records = append(records, entry)
	}

	var entries = []models.Entry{}
	for _, e := range records {
		var entry models.Entry = models.NewEntry(e.Uid, e.Project, e.Note.String, e.EntryDatetime)
		var properties []Property = db.GetProperties(entry.Uid)
		for _, p := range properties {
			entry.AddEntryProperty(p.Name.String, p.Value.String)
		}
		entries = append(entries, entry)
	}

	return entries
}

func CreateArchiveFile(entryWithProperty []EntryWithProperty, compress bool) {
	// Create our unique archive file.
	var filename = constants.APPLICATION_NAME_LOWERCASE + "_archive_" + carbon.Now(carbon.Local).ToShortDateTimeString()
	archiveFile, err := os.Create(filename + ".csv")
	if err != nil {
		log.Fatalf("%s: Error trying to create archive file. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}
	defer archiveFile.Close()

	_, err = archiveFile.WriteString("uid,project,note,entry_date_time,name,value\n")
	if err != nil {
		log.Fatalf("%s: Error writing to archive file. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	// Write each record to the archive file.
	for _, ewp := range entryWithProperty {
		_, err = archiveFile.WriteString(fmt.Sprintf("%d, %s, %s, %s, %s, %s\n", ewp.Uid, ewp.Project, ewp.Note.String, ewp.EntryDatetime, ewp.Name.String, ewp.Value.String))
		if err != nil {
			log.Fatalf("%s: Error writing to archive file. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}
	}

	// Flush the archive file to disk so it can be closed.
	archiveFile.Sync()
	archiveFile.Close()

	if compress {
		// Open the original archive file.
		originalFile, err := os.Open(filename + ".csv")
		if err != nil {
			log.Fatalf("%s: Error opening original archive file. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}
		defer originalFile.Close()

		// Create a new gzipped file.
		gzippedFile, err := os.Create(filename + ".csv.gz")
		if err != nil {
			log.Fatalf("%s: Error creating gzip file. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}
		defer gzippedFile.Close()

		// Create a new gzip writer.
		gzipWriter := gzip.NewWriter(gzippedFile)
		defer gzipWriter.Close()

		// Copy the contents of the original file to the gzip writer.
		_, err = io.Copy(gzipWriter, originalFile)
		if err != nil {
			log.Fatalf("%s: Error writing to gzip file. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}

		// Flush the gzip writer to ensure all data is written.
		gzipWriter.Flush()

		// Delete the original archive file.
		originalFile.Close()
		err = os.Remove(filename + ".csv")
		if err != nil {
			log.Fatalf("%s: Error deleting original archive file after compressing. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}
	}
}

func (db *Database) NukePriorYearsEntries(dryRun bool, year int, archive bool, compress bool) int64 {
	var count int64 = 0
	var query strings.Builder

	if !dryRun {
		var archiveRecords = []EntryWithProperty{}
		var uuids string = constants.EMPTY
		var s string = fmt.Sprintf("%s != '%d';", "SELECT e.uid, e.project, e.note, e.entry_datetime, p.name, p.value FROM entry e JOIN property p ON p.entry_uid = e.uid WHERE strftime('%Y', e.entry_datetime)", year)
		results, err := db.Conn.Query(s)
		if err != nil {
			log.Fatalf("%s: Error trying to retrieve Entry records. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}

		// Loop over our results.
		var lastUid int64 = -1
		for results.Next() {
			var ewp EntryWithProperty
			err = results.Scan(&ewp.Uid, &ewp.Project, &ewp.Note, &ewp.EntryDatetime, &ewp.Name, &ewp.Value)
			if err != nil {
				log.Fatalf("%s: Error trying to Scan EntriesWithProperty results into data structure. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
				os.Exit(1)
			}

			// Save the uid of the record being deleted.
			if strings.EqualFold(uuids, constants.EMPTY) {
				uuids = fmt.Sprintf("%d", ewp.Uid)
			} else {
				if lastUid != ewp.Uid {
					uuids = fmt.Sprintf("%s, %d", uuids, ewp.Uid)
				}
			}
			lastUid = ewp.Uid

			// If the user wants an archive of the records being deleted, save
			// the information in a collection.
			if archive {
				archiveRecords = append(archiveRecords, ewp)
			}
		}

		results.Close()

		// If the user wants an archive, write the archived collection to a
		// file.
		if archive {
			CreateArchiveFile(archiveRecords, compress)
		}

		// Create a transaction.
		tx, err := db.Conn.BeginTx(db.Context, nil)
		if err != nil {
			log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}

		// Via the transaction, delete all the entry and associated property records.
		query.WriteString(fmt.Sprintf("DELETE FROM entry WHERE uid IN (%s)", uuids))
		_, err = tx.ExecContext(db.Context, query.String())
		if err != nil {
			log.Fatalf("%s: Error trying to delete all entry records prior to %d. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), year, err.Error())
			tx.Rollback()
			os.Exit(1)
		} else {
			query.Reset()
			query.WriteString(fmt.Sprintf("DELETE FROM property WHERE entry_uid IN (%s)", uuids))
			_, err = tx.ExecContext(db.Context, query.String())
			if err != nil {
				log.Fatalf("%s: Error trying to delete all property records prior to %d. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), year, err.Error())
				tx.Rollback()
				os.Exit(1)
			}

			// Commit our changes to the database.
			err = tx.Commit()
			if err != nil {
				log.Fatalf("%s: Error committing transaction. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
				os.Exit(1)
			}
		}
	} else {
		query.WriteString(fmt.Sprintf("%s != '%d';", "SELECT COUNT(*) FROM entry WHERE strftime('%Y', entry_datetime)", year))
		result, err := db.Conn.QueryContext(db.Context, query.String())
		if err != nil {
			log.Fatalf("%s: Error trying to retrieve count of entries. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}

		result.Next()
		err = result.Scan(&count)
		if err != nil {
			log.Fatalf("%s: Error trying to Scan count. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}

		result.Close()
	}

	return count
}

func (db *Database) NukeAllEntries(dryRun bool, archive bool, compress bool) int64 {
	var count int64 = 0

	if !dryRun {
		var archiveRecords = []EntryWithProperty{}
		var s string = "SELECT e.uid, e.project, e.note, e.entry_datetime, p.name, p.value FROM entry e JOIN property p ON p.entry_uid = e.uid ORDER BY e.uid"
		results, err := db.Conn.Query(s)
		if err != nil {
			log.Fatalf("%s: Error trying to retrieve Entry records. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}

		// Loop over our results.
		for results.Next() {
			var ewp EntryWithProperty
			err = results.Scan(&ewp.Uid, &ewp.Project, &ewp.Note, &ewp.EntryDatetime, &ewp.Name, &ewp.Value)
			if err != nil {
				log.Fatalf("%s: Error trying to Scan EntriesWithProperty results into data structure. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
				os.Exit(1)
			}

			// If the user wants an archive of the records being deleted, save
			// the information in a collection.
			if archive {
				archiveRecords = append(archiveRecords, ewp)
			}
		}

		// If the user wants an archive, write the archived collection to a
		// file.
		if archive {
			CreateArchiveFile(archiveRecords, compress)
		}

		// Create a transaction.
		tx, err := db.Conn.BeginTx(db.Context, nil)
		if err != nil {
			log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}

		// Via the transaction, delete all the entry and associated property records.
		_, err = tx.ExecContext(db.Context, "DELETE FROM entry;")
		if err != nil {
			log.Fatalf("%s: Error trying to delete all entry records. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			tx.Rollback()
			os.Exit(1)
		} else {
			_, err = tx.ExecContext(db.Context, "DELETE FROM property;")
			if err != nil {
				log.Fatalf("%s: Error trying to delete all property records. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
				tx.Rollback()
				os.Exit(1)
			} else {
				err = tx.Commit()
				if err != nil {
					log.Fatalf("%s: Error committing transaction. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
					os.Exit(1)
				}
			}
		}
	} else {
		count = db.GetCountEntries()
		log.Printf("%d entries would have been nuked.", count)
	}

	return count
}

// UpdateEntry updates the entry's project, note and date/time when they are not
// empty, and replaces its task and ticket properties when the entry has them.
func (db *Database) UpdateEntry(entry models.Entry) {
	var sets []string
	var args []any

	if entry.Project != constants.EMPTY {
		sets = append(sets, "project = ?")
		args = append(args, entry.Project)
	}

	if len(entry.Note) > 0 {
		sets = append(sets, "note = ?")
		args = append(args, entry.Note)
	}

	if entry.EntryDatetime != constants.EMPTY {
		sets = append(sets, "entry_datetime = ?")
		args = append(args, entry.EntryDatetime)
	}

	tx, err := db.Conn.BeginTx(db.Context, nil)
	if err != nil {
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	if len(sets) > 0 {
		var query string = "UPDATE entry SET " + strings.Join(sets, ", ") + " WHERE uid = ?;"
		args = append(args, entry.Uid)

		if viper.GetBool(constants.DEBUG) {
			log.Printf("Query[%s] Args[%v]\n", query, args)
		}

		db.execOrRollback(tx, query, args...)
	}

	var tasks []string
	for _, p := range entry.Properties {
		if strings.EqualFold(p.Name, constants.TASK) && len(p.Value) > 0 {
			tasks = append(tasks, p.Value)
		}
	}

	if len(tasks) > 0 {
		db.execOrRollback(tx, "DELETE FROM property WHERE entry_uid = ? AND name = ?;", entry.Uid, constants.TASK)
		for _, task := range tasks {
			db.execOrRollback(tx, "INSERT INTO property (entry_uid, name, value) VALUES (?, ?, ?);", entry.Uid, constants.TASK, task)
		}
	}

	var ticket = entry.GetTicketAsString()
	if !stringUtils.IsBlank(ticket) {
		db.setPropertyTx(tx, entry.Uid, constants.TICKET, ticket)
	}

	err = tx.Commit()
	if err != nil {
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}
}

// UpdateEntryNote sets the entry's note, which may be empty.
func (db *Database) UpdateEntryNote(entryUid int64, note string) {
	_, err := db.Conn.ExecContext(db.Context, "UPDATE entry SET note = ? WHERE uid = ?;", note, entryUid)
	if err != nil {
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}
}

// UpdateEntryPushed records the current UTC time as the entry's pushed value.
func (db *Database) UpdateEntryPushed(entryUid int64) {
	db.SetEntryProperty(entryUid, constants.PUSHED, carbon.Now().ToIso8601String(carbon.UTC))
}

// SetEntryProperty updates the named property of the entry, inserting it when
// the entry does not have one yet.
func (db *Database) SetEntryProperty(entryUid int64, name string, value string) {
	tx, err := db.Conn.BeginTx(db.Context, nil)
	if err != nil {
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	db.setPropertyTx(tx, entryUid, name, value)

	err = tx.Commit()
	if err != nil {
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}
}

// RemoveEntryProperty deletes every property of the entry with the given name.
func (db *Database) RemoveEntryProperty(entryUid int64, name string) {
	_, err := db.Conn.ExecContext(db.Context, "DELETE FROM property WHERE entry_uid = ? AND name = ?;", entryUid, name)
	if err != nil {
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}
}

func (db *Database) setPropertyTx(tx *sql.Tx, entryUid int64, name string, value string) {
	result := db.execOrRollback(tx, "UPDATE property SET value = ? WHERE entry_uid = ? AND name = ?;", value, entryUid, name)

	affected, err := result.RowsAffected()
	if err == nil && affected == 0 {
		db.execOrRollback(tx, "INSERT INTO property (entry_uid, name, value) VALUES (?, ?, ?);", entryUid, name, value)
	}
}

func (db *Database) execOrRollback(tx *sql.Tx, query string, args ...any) sql.Result {
	result, err := tx.ExecContext(db.Context, query, args...)
	if err != nil {
		_ = tx.Rollback()
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	return result
}

// DeleteEntry deletes the entry and all of its properties.
func (db *Database) DeleteEntry(entryUid int64) {
	tx, err := db.Conn.BeginTx(db.Context, nil)
	if err != nil {
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	db.execOrRollback(tx, "DELETE FROM property WHERE entry_uid = ?;", entryUid)
	db.execOrRollback(tx, "DELETE FROM entry WHERE uid = ?;", entryUid)

	err = tx.Commit()
	if err != nil {
		log.Fatalf("%s: %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}
}

// GetEntriesBetween returns every entry, with its properties, whose date/time
// falls between start and end inclusive, ordered by date/time.
func (db *Database) GetEntriesBetween(start carbon.Carbon, end carbon.Carbon) []models.Entry {
	return db.GetEntriesForToday(start, end)
}

// GetNextEntryUid returns the uid of the first entry recorded after the given
// UTC ISO8601 date/time.
func (db *Database) GetNextEntryUid(entryDatetime string) (int64, bool) {
	var uid int64
	err := db.Conn.QueryRowContext(db.Context,
		"SELECT e.uid FROM entry e WHERE e.entry_datetime > ? ORDER BY e.entry_datetime LIMIT 1;", entryDatetime).Scan(&uid)
	if err == sql.ErrNoRows {
		return constants.UNKNOWN_UID, false
	}
	if err != nil {
		log.Fatalf("%s: Error trying to retrieve the next entry. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	return uid, true
}

// GetDistinctProjectTasks returns every distinct project+task combination that
// has been recorded, excluding hello and break entries.
func (db *Database) GetDistinctProjectTasks() []string {
	results, err := db.Conn.QueryContext(db.Context, `
		SELECT e.uid, e.project, COALESCE(p.value, '')
		FROM entry e
		LEFT JOIN property p ON p.entry_uid = e.uid AND p.name = ?
		WHERE e.project NOT IN (?, ?)
		ORDER BY e.uid, p.rowid;`, constants.TASK, constants.HELLO, constants.BREAK)
	if err != nil {
		log.Fatalf("%s: Error trying to retrieve project+task values. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}
	defer results.Close()

	var order []int64
	var byUid = map[int64]string{}
	for results.Next() {
		var uid int64
		var project, task string
		if err := results.Scan(&uid, &project, &task); err != nil {
			log.Fatalf("%s: Error trying to scan project+task values. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}

		value, found := byUid[uid]
		if !found {
			order = append(order, uid)
			value = project
		}

		if len(task) > 0 {
			value += constants.TASK_DELIMITER + task
		}
		byUid[uid] = value
	}

	var seen = map[string]bool{}
	var distinct []string
	for _, uid := range order {
		if !seen[byUid[uid]] {
			seen[byUid[uid]] = true
			distinct = append(distinct, byUid[uid])
		}
	}

	return distinct
}

// GetDistinctPropertyValues returns the distinct non-empty values recorded for
// the named property.
func (db *Database) GetDistinctPropertyValues(name string) []string {
	results, err := db.Conn.QueryContext(db.Context,
		"SELECT DISTINCT p.value FROM property p WHERE p.name = ? AND p.value <> '' ORDER BY p.value;", name)
	if err != nil {
		log.Fatalf("%s: Error trying to retrieve property values. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}
	defer results.Close()

	var values []string
	for results.Next() {
		var value string
		if err := results.Scan(&value); err != nil {
			log.Fatalf("%s: Error trying to scan property values. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}
		values = append(values, value)
	}

	return values
}

// GetDistinctProjects returns every distinct project, excluding hello and break.
func (db *Database) GetDistinctProjects() []string {
	results, err := db.Conn.QueryContext(db.Context,
		"SELECT DISTINCT e.project FROM entry e WHERE e.project NOT IN (?, ?) ORDER BY e.project;", constants.HELLO, constants.BREAK)
	if err != nil {
		log.Fatalf("%s: Error trying to retrieve projects. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}
	defer results.Close()

	var values []string
	for results.Next() {
		var value string
		if err := results.Scan(&value); err != nil {
			log.Fatalf("%s: Error trying to scan projects. %s\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
			os.Exit(1)
		}
		values = append(values, value)
	}

	return values
}

// CountOrphanedProperties returns the number of property rows whose entry no
// longer exists.
func (db *Database) CountOrphanedProperties() int64 {
	var count int64
	err := db.Conn.QueryRowContext(db.Context,
		"SELECT COUNT(*) FROM property WHERE entry_uid NOT IN (SELECT uid FROM entry);").Scan(&count)
	if err != nil {
		log.Fatalf("%s: Error trying to count orphaned properties. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	return count
}

// DeleteOrphanedProperties deletes the property rows whose entry no longer
// exists and returns how many were deleted.
func (db *Database) DeleteOrphanedProperties() int64 {
	result, err := db.Conn.ExecContext(db.Context,
		"DELETE FROM property WHERE entry_uid NOT IN (SELECT uid FROM entry);")
	if err != nil {
		log.Fatalf("%s: Error trying to delete orphaned properties. %s.\n", color.RedString(constants.FATAL_NORMAL_CASE), err.Error())
		os.Exit(1)
	}

	count, _ := result.RowsAffected()
	return count
}
