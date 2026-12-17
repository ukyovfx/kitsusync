// Package kitsu provides methods for Kitsu task management software
package kitsu

import (
	"app/src/utils/config"
	"app/src/utils/request"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
)

// kitsuBase は Kitsu ベース URL を返す。
// 環境変数 KITSU_HOSTNAME が設定されている場合はそちらを優先する。
// これにより管理画面（/bot/admin/bot）で設定した Hostname が反映される。
// 呼び出し側は "api/..." を連結するため、どの経路でも末尾の "/" を1つに揃える。
func kitsuBase() string {
	if h := os.Getenv("KITSU_API_BASE_URL"); h != "" {
		return normalizeKitsuBase(h)
	}
	if h := os.Getenv("KITSU_HOSTNAME"); h != "" {
		return normalizeKitsuBase(h)
	}
	return normalizeKitsuBase(config.Read().Kitsu.Hostname)
}

// normalizeKitsuBase は末尾の "/" と "/api" を取り除き、"/" 終端に正規化する。
func normalizeKitsuBase(h string) string {
	h = strings.TrimRight(h, "/")
	h = strings.TrimSuffix(h, "/api")
	h = strings.TrimRight(h, "/")
	return h + "/"
}

type Task struct {
	Assignees       []string    `json:"assignees,omitempty"`
	ID              string      `json:"id,omitempty"`
	CreatedAt       string      `json:"created_at,omitempty"`
	UpdatedAt       string      `json:"updated_at,omitempty"`
	Name            string      `json:"name,omitempty"`
	LastCommentDate string      `json:"last_comment_date,omitempty"`
	Data            interface{} `json:"data,omitempty"`
	ProjectID       string      `json:"project_id,omitempty"`
	TaskTypeID      string      `json:"task_type_id,omitempty"`
	TaskStatusID    string      `json:"task_status_id,omitempty"`
	EntityID        string      `json:"entity_id,omitempty"`
	AssignerID      string      `json:"assigner_id,omitempty"`
	Type            string      `json:"type,omitempty"`
}
type Tasks struct {
	Each []Task
}

type Person struct {
	ID                        string   `json:"id,omitempty"`
	CreatedAt                 string   `json:"created_at,omitempty"`
	UpdatedAt                 string   `json:"updated_at,omitempty"`
	FirstName                 string   `json:"first_name,omitempty"`
	LastName                  string   `json:"last_name,omitempty"`
	Email                     string   `json:"email,omitempty"`
	Phone                     string   `json:"phone,omitempty"`
	Active                    bool     `json:"active,omitempty"`
	Archived                  bool     `json:"archived,omitempty"`
	IsBot                     bool     `json:"is_bot,omitempty"`
	LastPresence              string   `json:"last_presence,omitempty"`
	DesktopLogin              string   `json:"desktop_login,omitempty"`
	Timezone                  string   `json:"timezone,omitempty"`
	Locale                    string   `json:"locale,omitempty"`
	Role                      string   `json:"role,omitempty"`
	ProjectRole               string   `json:"project_role,omitempty"`
	Position                  string   `json:"position,omitempty"`
	Departments               []string `json:"departments,omitempty"`
	HasAvatar                 bool     `json:"has_avatar,omitempty"`
	NotificationsEnabled      bool     `json:"notifications_enabled,omitempty"`
	NotificationsSlackEnabled bool     `json:"notifications_slack_enabled,omitempty"`
	NotificationsSlackUserid  string   `json:"notifications_slack_userid,omitempty"`
	Type                      string   `json:"type,omitempty"`
	FullName                  string   `json:"full_name,omitempty"`
}

type Persons struct {
	Each []Person
}

type Entity struct {
	EntitiesOut     []interface{} `json:"entities_out,omitempty"`
	InstanceCasting []interface{} `json:"instance_casting,omitempty"`
	CreatedAt       string        `json:"created_at,omitempty"`
	UpdatedAt       string        `json:"updated_at,omitempty"`
	ID              string        `json:"id,omitempty"`
	Name            string        `json:"name,omitempty"`
	Code            interface{}   `json:"code,omitempty"`
	Description     interface{}   `json:"description,omitempty"`
	ShotgunID       interface{}   `json:"shotgun_id,omitempty"`
	Canceled        bool          `json:"canceled,omitempty"`
	NbFrames        interface{}   `json:"nb_frames,omitempty"`
	ProjectID       string        `json:"project_id,omitempty"`
	EntityTypeID    string        `json:"entity_type_id,omitempty"`
	ParentID        string        `json:"parent_id,omitempty"`
	SourceID        interface{}   `json:"source_id,omitempty"`
	PreviewFileID   interface{}   `json:"preview_file_id,omitempty"`
	Data            interface{}   `json:"data,omitempty"`
	EntitiesIn      []interface{} `json:"entities_in,omitempty"`
	Type            string        `json:"type,omitempty"`
}

type Entities struct {
	Each []Entity
}

type EntityType struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

type EntityTypes struct {
	Each []EntityType
}

type TaskStatuses struct {
	Each []TaskStatus
}

type TaskStatus struct {
	ID                string      `json:"id,omitempty"`
	CreatedAt         string      `json:"created_at,omitempty"`
	UpdatedAt         string      `json:"updated_at,omitempty"`
	Name              string      `json:"name,omitempty"`
	ShortName         string      `json:"short_name,omitempty"`
	Color             string      `json:"color,omitempty"`
	IsDone            bool        `json:"is_done,omitempty"`
	IsArtistAllowed   bool        `json:"is_artist_allowed,omitempty"`
	IsClientAllowed   bool        `json:"is_client_allowed,omitempty"`
	IsRetake          bool        `json:"is_retake,omitempty"`
	IsFeedbackRequest bool        `json:"is_feedback_request,omitempty"`
	ShotgunID         interface{} `json:"shotgun_id,omitempty"`
	IsReviewable      bool        `json:"is_reviewable,omitempty"`
	Type              string      `json:"type,omitempty"`
}

type Comment struct {
	ID           string      `json:"id,omitempty"`
	CreatedAt    string      `json:"created_at,omitempty"`
	UpdatedAt    string      `json:"updated_at,omitempty"`
	ShotgunID    interface{} `json:"shotgun_id,omitempty"`
	ObjectID     string      `json:"object_id,omitempty"`
	PersonID     string      `json:"person_id,omitempty"`
	TaskStatusID string      `json:"task_status_id,omitempty"`
	Text         string      `json:"text,omitempty"`
	// Mentions holds the person IDs @-mentioned in the comment (Zou fills it).
	Mentions []string `json:"mentions,omitempty"`
}

type Comments struct {
	Each []Comment
}

type TaskType struct {
	ID             string `json:"id,omitempty"`
	Name           string `json:"name,omitempty"`
	ShortName      string `json:"short_name,omitempty"`
	ForEntity      string `json:"for_entity,omitempty"`
	DepartmentID   string `json:"department_id,omitempty"`
	DepartmentName string `json:"department_name,omitempty"`
	Active         bool   `json:"active,omitempty"`
	Archived       bool   `json:"archived,omitempty"`
	IsArchived     bool   `json:"is_archived,omitempty"`
}

type TaskTypes struct {
	Each []TaskType
}

type Project struct {
	ID              string `json:"id,omitempty"`
	Name            string `json:"name,omitempty"`
	ProjectStatusID string `json:"project_status_id,omitempty"`
}

type Projects struct {
	Each []Project
}

type ProjectStatus struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

type ProjectStatuses struct {
	Each []ProjectStatus
}

type MessagePayload struct {
	PreviousStatusName   string // we store task status from DB and consider it 'old/prevous'
	IsCommentOnly        bool   // true when only the comment changed (no status/timestamp change)
	IsAssignNotification bool   // true when this is a fresh task-assign notification (status was none in the prior poll)
	CommentsUnavailable  bool   // true when the comments LIST fetch failed this poll; comment diffing is skipped
	Project              struct {
		Project
	}
	Entity struct {
		Entity
	}
	EntityType struct {
		EntityType
	}
	Parent struct {
		Entity
	}
	Task struct {
		Task
	}
	TaskType struct {
		TaskType
	}
	TaskStatus struct {
		TaskStatus
	}
	LatestComment struct {
		Comment struct {
			Comment
		}
		Author struct {
			Person
		}
	}
	StatusChangeAuthor struct {
		Person
	}
	Assignees []Person
}

func GetCommentsWithError() (Comments, error) {
	return GetCommentsWithContext(context.Background())
}

func GetCommentsWithContext(ctx context.Context) (Comments, error) {
	path := kitsuBase() + "api/data/comments"
	response := Comments{}
	_, err := request.DoWithError(ctx, os.Getenv("KitsuJWTToken"), http.MethodGet, path, nil, &response.Each)

	return response, err
}

// ConnectionKey identifies the current Kitsu connection (API base and token) for
// caches that must not outlive it. Only a digest is returned; the token itself
// is never exposed.
func ConnectionKey() string {
	sum := sha256.Sum256([]byte(kitsuBase() + "\x00" + os.Getenv("KitsuJWTToken")))
	return hex.EncodeToString(sum[:])
}

// GetTaskCommentsWithError reads one task's comments. Unlike the comments LIST
// endpoint (admin only on Zou 1.1.x), this one works for any account on the
// task's project team.
func GetTaskCommentsWithError(taskID string) (Comments, error) {
	return GetTaskCommentsWithContext(context.Background(), taskID)
}

func GetTaskCommentsWithContext(ctx context.Context, taskID string) (Comments, error) {
	path := kitsuBase() + "api/data/tasks/" + url.PathEscape(taskID) + "/comments"
	response := Comments{}
	_, err := request.DoWithError(ctx, os.Getenv("KitsuJWTToken"), http.MethodGet, path, nil, &response.Each)

	return response, err
}

// GetTaskWithContext reads one task.
func GetTaskWithContext(ctx context.Context, taskID string) (Task, error) {
	path := kitsuBase() + "api/data/tasks/" + url.PathEscape(taskID)
	response := Task{}
	_, err := request.DoWithError(ctx, os.Getenv("KitsuJWTToken"), http.MethodGet, path, nil, &response)

	return response, err
}

// commentWriteRequest is the body Zou accepts for a new task comment. Zou
// 1.1.x only accepts comment writes on the actions route (the data route
// answers 405), and the text field there is named "comment". The task
// status ID is the task's current one: a comment written by kitsusync
// speaks on the task, it never moves it.
type commentWriteRequest struct {
	Comment      string `json:"comment"`
	TaskStatusID string `json:"task_status_id,omitempty"`
}

// PostTaskCommentWithContext writes one comment on a task as the bot
// account. Callers put the human attribution inside the text itself (the
// kitsusync-replier marker), because Zou records the bot as the author.
func PostTaskCommentWithContext(ctx context.Context, taskID, text, taskStatusID string) (Comment, error) {
	path := kitsuBase() + "api/actions/tasks/" + url.PathEscape(taskID) + "/comment"
	response := Comment{}
	payload := commentWriteRequest{Comment: text, TaskStatusID: strings.TrimSpace(taskStatusID)}
	_, err := request.DoWithError(ctx, os.Getenv("KitsuJWTToken"), http.MethodPost, path, payload, &response)

	return response, err
}

// GetProjectTasksWithError reads one project's tasks, with assignees.
func GetProjectTasksWithError(projectID string) (Tasks, error) {
	return GetProjectTasksWithContext(context.Background(), projectID)
}

func GetProjectTasksWithContext(ctx context.Context, projectID string) (Tasks, error) {
	path := kitsuBase() + "api/data/projects/" + url.PathEscape(projectID) + "/tasks?relations=true"
	response := Tasks{}
	_, err := request.DoWithError(ctx, os.Getenv("KitsuJWTToken"), http.MethodGet, path, nil, &response.Each)

	return response, err
}

func GetTasksWithError() (Tasks, error) {
	return GetTasksWithContext(context.Background())
}

func GetTasksWithContext(ctx context.Context) (Tasks, error) {
	path := kitsuBase() + "api/data/tasks?relations=true"
	response := Tasks{}
	_, err := request.DoWithError(ctx, os.Getenv("KitsuJWTToken"), http.MethodGet, path, nil, &response.Each)

	return response, err
}

func GetPersons() Persons {
	response, _ := GetPersonsWithError()
	return response
}

func GetPersonsWithError() (Persons, error) {
	return GetPersonsWithContext(context.Background())
}

func GetPersonsWithContext(ctx context.Context) (Persons, error) {
	return getPersonsWithContext(ctx, "", os.Getenv("KitsuJWTToken"))
}

// GetPersonsWithCredentials reads the global person directory using the
// caller's already-validated runtime endpoint and credential. This keeps
// persisted runtime credentials authoritative without copying them into the
// legacy KitsuJWTToken environment variable.
func GetPersonsWithCredentials(baseURL, token string) (Persons, error) {
	return getPersonsWithContext(context.Background(), baseURL, token)
}

func getPersonsWithContext(ctx context.Context, baseURL, token string) (Persons, error) {
	path := kitsuBaseFor(baseURL) + "api/data/persons/"
	response := Persons{}
	_, err := request.DoWithError(ctx, token, http.MethodGet, path, nil, &response.Each)

	return response, err
}

func GetEntitiesWithError() (Entities, error) {
	return GetEntitiesWithContext(context.Background())
}

func GetEntitiesWithContext(ctx context.Context) (Entities, error) {
	path := kitsuBase() + "api/data/entities/"
	response := Entities{}
	_, err := request.DoWithError(ctx, os.Getenv("KitsuJWTToken"), http.MethodGet, path, nil, &response.Each)

	return response, err
}

// GetProjectEntitiesWithContext reads all entities belonging to one project,
// avoiding the unbounded global /api/data/entities/ listing. Zou has no
// /projects/<id>/entities route; the project filter is a query parameter on
// the entities listing (verified against the production Zou 2026-12-02).
func GetProjectEntitiesWithContext(ctx context.Context, projectID string) (Entities, error) {
	path := kitsuBase() + "api/data/entities/?project_id=" + url.QueryEscape(projectID)
	response := Entities{}
	_, err := request.DoWithError(ctx, os.Getenv("KitsuJWTToken"), http.MethodGet, path, nil, &response.Each)

	return response, err
}

func GetEntityTypesWithError() (EntityTypes, error) {
	return GetEntityTypesWithContext(context.Background())
}

func GetEntityTypesWithContext(ctx context.Context) (EntityTypes, error) {
	path := kitsuBase() + "api/data/entity-types/"
	response := EntityTypes{}
	_, err := request.DoWithError(ctx, os.Getenv("KitsuJWTToken"), http.MethodGet, path, nil, &response.Each)

	return response, err
}

func GetTaskStatusesWithError() (TaskStatuses, error) {
	return GetTaskStatusesWithContext(context.Background())
}

func GetTaskStatusesWithContext(ctx context.Context) (TaskStatuses, error) {
	path := kitsuBase() + "api/data/task-status/"
	response := TaskStatuses{}
	_, err := request.DoWithError(ctx, os.Getenv("KitsuJWTToken"), http.MethodGet, path, nil, &response.Each)

	return response, err
}

func GetTaskTypes() TaskTypes {
	response, _ := GetTaskTypesWithError()
	return response
}

func GetTaskTypesWithError() (TaskTypes, error) {
	return GetTaskTypesWithContext(context.Background())
}

func GetTaskTypesWithContext(ctx context.Context) (TaskTypes, error) {
	path := kitsuBase() + "api/data/task-types/"
	response := TaskTypes{}
	_, err := request.DoWithError(ctx, os.Getenv("KitsuJWTToken"), http.MethodGet, path, nil, &response.Each)

	return response, err
}

// GetProjectTaskTypes returns only the Task Types associated with a selected
// Production. The project-scoped endpoint is authoritative for setup; the
// global Task Type list is not a safe substitute because it can contain
// records unrelated to the selected Production.
func GetProjectTaskTypes(projectID string) TaskTypes {
	return getProjectTaskTypesWithCredentials("", os.Getenv("KitsuJWTToken"), projectID)
}

// GetProjectTaskTypesWithCredentials reads task types from a selected
// Production using an explicit runtime endpoint and credential.
func GetProjectTaskTypesWithCredentials(baseURL, token, projectID string) TaskTypes {
	return getProjectTaskTypesWithCredentials(baseURL, token, projectID)
}

func getProjectTaskTypesWithCredentials(baseURL, token, projectID string) TaskTypes {
	response := TaskTypes{}
	if projectID == "" {
		return response
	}
	path := kitsuBaseFor(baseURL) + "api/data/projects/" + url.PathEscape(projectID) + "/task-types"
	request.Do(token, http.MethodGet, path, nil, &response.Each)
	return response
}

// GetProjectTeam returns the read-only Production team from Zou.  This is
// distinct from the global person directory: a Production participant is
// scoped to one Production and is the authoritative source for assignment
// candidates on the Production detail page.
func GetProjectTeam(projectID string) []Person {
	if projectID == "" {
		return nil
	}
	var response []Person
	path := kitsuBase() + "api/data/projects/" + url.PathEscape(projectID) + "/team"
	request.Do(os.Getenv("KitsuJWTToken"), http.MethodGet, path, nil, &response)
	return response
}

// GetProjectTeamWithContext reads one Production's team using the runtime
// Kitsu base URL and JWT token, propagating ctx cancellation and errors.
func GetProjectTeamWithContext(ctx context.Context, projectID string) ([]Person, error) {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return nil, errors.New("Kitsu Production ID is required")
	}
	var response []Person
	path := kitsuBase() + "api/data/projects/" + url.PathEscape(projectID) + "/team"
	_, err := request.DoWithError(ctx, os.Getenv("KitsuJWTToken"), http.MethodGet, path, nil, &response)
	return response, err
}

// PersonNameUpdate is the explicit payload for updating a Kitsu person's
// first_name and last_name without omitting empty last_name.
type PersonNameUpdate struct {
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

// UpdatePersonNameWithContext updates a Kitsu person's first_name and last_name
// via PUT /api/data/persons/{id}.
func UpdatePersonNameWithContext(ctx context.Context, personID, firstName, lastName string) (Person, error) {
	return UpdatePersonNameWithCredentialsAndError(ctx, "", os.Getenv("KitsuJWTToken"), personID, firstName, lastName)
}

// UpdatePersonNameWithCredentialsAndError updates a Kitsu person's first_name
// and last_name via PUT /api/data/persons/{id} using the caller's validated
// runtime endpoint and credential, returning transport failures to the caller.
func UpdatePersonNameWithCredentialsAndError(ctx context.Context, baseURL, token, personID, firstName, lastName string) (Person, error) {
	personID = strings.TrimSpace(personID)
	if personID == "" {
		return Person{}, errors.New("Kitsu person ID is required")
	}
	var response Person
	path := kitsuBaseFor(baseURL) + "api/data/persons/" + url.PathEscape(personID)
	payload := PersonNameUpdate{FirstName: firstName, LastName: lastName}
	_, err := request.DoWithError(ctx, token, http.MethodPut, path, payload, &response)
	return response, err
}

// GetProjectTeamWithCredentialsAndError reads one Production's team using the
// caller's validated runtime endpoint and credential.
func GetProjectTeamWithCredentialsAndError(baseURL, token, projectID string) ([]Person, error) {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return nil, errors.New("Kitsu Production ID is required")
	}
	var response []Person
	path := kitsuBaseFor(baseURL) + "api/data/projects/" + url.PathEscape(projectID) + "/team"
	_, err := request.DoWithError(context.Background(), token, http.MethodGet, path, nil, &response)
	return response, err
}

func GetProjects() Projects {
	response, _ := GetProjectsWithError()
	return response
}

func GetProjectsWithError() (Projects, error) {
	return GetProjectsWithContext(context.Background())
}

func GetProjectsWithContext(ctx context.Context) (Projects, error) {
	return getProjectsWithContext(ctx, "", os.Getenv("KitsuJWTToken"))
}

// GetOpenProjectsWithContext reads only open projects from Zou so polling does
// not fetch tasks or entities for closed productions.
func GetOpenProjectsWithContext(ctx context.Context) (Projects, error) {
	path := kitsuBase() + "api/data/projects/open"
	response := Projects{}
	_, err := request.DoWithError(ctx, os.Getenv("KitsuJWTToken"), http.MethodGet, path, nil, &response.Each)

	return response, err
}

// GetProjectsWithCredentials reads live Productions using the caller's
// already-validated runtime endpoint and credential.
func GetProjectsWithCredentials(baseURL, token string) (Projects, error) {
	return getProjectsWithContext(context.Background(), baseURL, token)
}

func getProjectsWithContext(ctx context.Context, baseURL, token string) (Projects, error) {
	path := kitsuBaseFor(baseURL) + "api/data/projects/"
	response := Projects{}
	_, err := request.DoWithError(ctx, token, http.MethodGet, path, nil, &response.Each)

	return response, err
}

func kitsuBaseFor(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return kitsuBase()
	}
	h := strings.TrimRight(strings.TrimSpace(raw), "/")
	h = strings.TrimSuffix(h, "/api")
	return h + "/"
}

// GetProjectTaskTypesWithCredentialsAndError reads Task Types for one Production
// with the caller's validated runtime endpoint and credential, returning transport
// and response decoding failures to callers that require a complete resolution.
func GetProjectTaskTypesWithCredentialsAndError(baseURL, token, projectID string) (TaskTypes, error) {
	response := TaskTypes{}
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return response, errors.New("Kitsu Production ID is required")
	}
	path := kitsuBaseFor(baseURL) + "api/data/projects/" + url.PathEscape(projectID) + "/task-types"
	_, err := request.DoWithError(context.Background(), token, http.MethodGet, path, nil, &response.Each)
	return response, err
}

// GetPersonWithCredentials reads a person's detail, including Department
// memberships, using the supplied validated runtime endpoint and credential.
func GetPersonWithCredentials(baseURL, token, personID string) (Person, error) {
	person := Person{}
	personID = strings.TrimSpace(personID)
	if personID == "" {
		return person, errors.New("Kitsu person ID is required")
	}
	path := kitsuBaseFor(baseURL) + "api/data/persons/" + url.PathEscape(personID) + "?relations=true"
	_, err := request.DoWithError(context.Background(), token, http.MethodGet, path, nil, &person)
	return person, err
}

// EffectiveProductionRole applies Kitsu's Production membership role rules.
// A global admin remains an admin; otherwise a Production-specific role
// overrides the global role when present.
func EffectiveProductionRole(person Person) string {
	globalRole := strings.ToLower(strings.TrimSpace(person.Role))
	if globalRole == "admin" {
		return globalRole
	}
	if projectRole := strings.ToLower(strings.TrimSpace(person.ProjectRole)); projectRole != "" {
		return projectRole
	}
	return globalRole
}

// IsSupervisorPosition reports whether a Kitsu person's position is Supervisor.
func IsSupervisorPosition(person Person) bool {
	return strings.EqualFold(strings.TrimSpace(person.Position), "supervisor")
}

type ProjectTaskTypeSupervisorResolution struct {
	TaskType    TaskType
	Team        []Person
	Supervisors []Person
}

// GetProjectTaskTypeSupervisorResolutionWithCredentials resolves one exact
// Task Type and its eligible current Production Team Supervisors. Kitsu
// remains the source of truth; results are never cached or persisted.
func GetProjectTaskTypeSupervisorResolutionWithCredentials(baseURL, token, projectID, taskTypeID string) (ProjectTaskTypeSupervisorResolution, error) {
	var result ProjectTaskTypeSupervisorResolution
	projectID = strings.TrimSpace(projectID)
	taskTypeID = strings.TrimSpace(taskTypeID)
	if projectID == "" || taskTypeID == "" {
		return result, errors.New("Kitsu Production ID and Task Type ID are required")
	}

	taskTypes, err := GetProjectTaskTypesWithCredentialsAndError(baseURL, token, projectID)
	if err != nil {
		return result, fmt.Errorf("read Kitsu Production Task Types: %w", err)
	}
	var selected *TaskType
	for i := range taskTypes.Each {
		if taskTypes.Each[i].ID != taskTypeID {
			continue
		}
		if selected != nil {
			return result, fmt.Errorf("Kitsu Task Type ID %q is ambiguous", taskTypeID)
		}
		selected = &taskTypes.Each[i]
	}
	if selected == nil {
		return result, fmt.Errorf("Kitsu Task Type ID %q was not found in Production %q", taskTypeID, projectID)
	}
	departmentID := strings.TrimSpace(selected.DepartmentID)

	team, err := GetProjectTeamWithCredentialsAndError(baseURL, token, projectID)
	if err != nil {
		return result, fmt.Errorf("read Kitsu Production team: %w", err)
	}
	result.TaskType = *selected
	result.Team = team
	supervisors, err := GetDepartmentSupervisorsForProductionTeamWithCredentials(baseURL, token, departmentID, team)
	if err != nil {
		return result, err
	}
	result.Supervisors = supervisors
	return result, nil
}

// GetProjectTaskTypeSupervisorsWithCredentials resolves the Supervisors for an
// exact Task Type ID in one Production.
func GetProjectTaskTypeSupervisorsWithCredentials(baseURL, token, projectID, taskTypeID string) ([]Person, error) {
	resolution, err := GetProjectTaskTypeSupervisorResolutionWithCredentials(baseURL, token, projectID, taskTypeID)
	return resolution.Supervisors, err
}

// GetDepartmentSupervisorsForProductionTeamWithCredentials resolves active,
// non-archived, non-bot members in the supplied live Production team whose Kitsu
// position is Supervisor and whose Departments include departmentID. An empty
// departmentID resolves to nobody. The caller can reuse a team read already
// made for the same page request.
func GetDepartmentSupervisorsForProductionTeamWithCredentials(baseURL, token, departmentID string, team []Person) ([]Person, error) {
	departmentID = strings.TrimSpace(departmentID)
	if departmentID == "" {
		return []Person{}, nil
	}
	teamByID := make(map[string]Person, len(team))
	for _, person := range team {
		id := strings.TrimSpace(person.ID)
		if id != "" {
			if _, exists := teamByID[id]; !exists {
				teamByID[id] = person
			}
		}
	}
	if len(teamByID) == 0 {
		return []Person{}, nil
	}

	candidateIDs := make(map[string]struct{})
	for personID, person := range teamByID {
		if !person.Active || person.Archived || person.IsBot || !IsSupervisorPosition(person) {
			continue
		}
		candidateIDs[personID] = struct{}{}
	}
	orderedIDs := make([]string, 0, len(candidateIDs))
	for personID := range candidateIDs {
		orderedIDs = append(orderedIDs, personID)
	}
	sort.Strings(orderedIDs)

	result := make([]Person, 0, len(orderedIDs))
	for _, personID := range orderedIDs {
		person, err := GetPersonWithCredentials(baseURL, token, personID)
		if err != nil {
			return nil, fmt.Errorf("read Kitsu Supervisor person %q: %w", personID, err)
		}
		if strings.TrimSpace(person.ID) != personID {
			return nil, fmt.Errorf("Kitsu person detail ID did not match requested Supervisor %q", personID)
		}
		teamPerson := teamByID[personID]
		if !IsSupervisorPosition(teamPerson) {
			return nil, fmt.Errorf("Kitsu person %q is not a Supervisor", personID)
		}
		if !personHasDepartment(person, departmentID) {
			continue
		}
		if strings.TrimSpace(person.FullName) == "" {
			person.FullName = strings.TrimSpace(person.FirstName + " " + person.LastName)
		}
		if strings.TrimSpace(person.FullName) == "" || strings.TrimSpace(person.Email) == "" {
			return nil, fmt.Errorf("Kitsu Supervisor person %q is missing name or email", personID)
		}
		person.Role = EffectiveProductionRole(teamPerson)
		person.ProjectRole = strings.TrimSpace(teamPerson.ProjectRole)
		if strings.TrimSpace(person.Position) == "" {
			person.Position = strings.TrimSpace(teamPerson.Position)
		}
		person.Active = teamPerson.Active
		person.Archived = teamPerson.Archived
		person.IsBot = teamPerson.IsBot
		result = append(result, person)
	}
	return result, nil
}

func personHasDepartment(person Person, departmentID string) bool {
	for _, dept := range person.Departments {
		if strings.TrimSpace(dept) == departmentID {
			return true
		}
	}
	return false
}
