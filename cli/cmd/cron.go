package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/amarbabu/spotUsage/cli/internal/apiclient"
	"github.com/spf13/cobra"
)

var cronCmd = &cobra.Command{
	Use:   "cron",
	Short: "Autonomous work scheduler: break large tasks into chunks and pace against your quota",
	Long: `The /cron skill is a way to work through large multi-step tasks while respecting
your Claude session and weekly usage limits. Start a cron job, add tasks to it,
and the skill will work through them, pausing and resuming automatically when
your usage approaches the configured thresholds.`,
}

var cronStartCmd = &cobra.Command{
	Use:   "start <description>",
	Short: "Create a new cron job with the given description",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		client := apiclient.New(APIURL())
		var job apiclient.CronJob
		if err := client.Post("/api/cron/jobs", map[string]string{"description": args[0]}, &job); err != nil {
			return err
		}

		fmt.Printf("Created job %s: %s\n", job.ID, job.Description)
		fmt.Printf("Status: %s\n", job.Status)
		return nil
	},
}

var cronAddTaskCmd = &cobra.Command{
	Use:   "add-task <job-id> <title>",
	Short: "Add a task to a cron job",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		jobID := args[0]
		title := args[1]

		client := apiclient.New(APIURL())
		var task apiclient.CronTask
		if err := client.Post(
			fmt.Sprintf("/api/cron/jobs/%s/tasks", jobID),
			map[string]string{"title": title},
			&task,
		); err != nil {
			return err
		}

		fmt.Printf("Added task %d: %s (ID: %s)\n", task.SequenceNumber, task.Title, task.ID)
		fmt.Printf("Status: %s\n", task.Status)
		return nil
	},
}

var cronSetStatusCmd = &cobra.Command{
	Use:   "set-status <task-id> <status>",
	Short: "Update a task's status (queued/running/sleeping/waiting_permission/waiting_input/done/error)",
	Long: `Update the status of a task. Common use:

  spotusage cron set-status <task-id> sleeping --resume-at 2026-07-10T21:50:00Z --session-id <session>
  spotusage cron set-status <task-id> done
  spotusage cron set-status <task-id> error --error "reason for error"`,
	Args: cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		taskID := args[0]
		status := args[1]

		resumeAtStr, _ := cmd.Flags().GetString("resume-at")
		sessionID, _ := cmd.Flags().GetString("session-id")
		errMsg, _ := cmd.Flags().GetString("error")

		req := map[string]interface{}{
			"status": status,
		}
		if resumeAtStr != "" {
			req["resume_at"] = resumeAtStr
		}
		if sessionID != "" {
			req["session_id"] = sessionID
		}
		if errMsg != "" {
			req["error_message"] = errMsg
		}

		client := apiclient.New(APIURL())
		var task apiclient.CronTask
		if err := client.Patch(
			fmt.Sprintf("/api/cron/tasks/%s", taskID),
			req,
			&task,
		); err != nil {
			return err
		}

		fmt.Printf("Updated task %s: status = %s\n", task.ID, task.Status)
		if task.ResumeAt != nil {
			fmt.Printf("Resume at: %s\n", task.ResumeAt.Format(time.RFC3339))
		}
		return nil
	},
}

var cronReorderCmd = &cobra.Command{
	Use:   "reorder <job-id> <up|down>",
	Short: "Move a job up or down one position in the priority queue",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		jobID := args[0]
		direction := args[1]
		if direction != "up" && direction != "down" {
			return fmt.Errorf("direction must be \"up\" or \"down\", got %q", direction)
		}

		client := apiclient.New(APIURL())
		var jobs []apiclient.CronJob
		if err := client.Patch(
			fmt.Sprintf("/api/cron/jobs/%s/priority", jobID),
			map[string]string{"direction": direction},
			&jobs,
		); err != nil {
			return err
		}

		fmt.Printf("Moved job %s %s. New queue order:\n", jobID, direction)
		for i, j := range jobs {
			marker := "  "
			if j.ID == jobID {
				marker = "->"
			}
			fmt.Printf("%s %d. [%s] %s (%s)\n", marker, i+1, j.Status, j.Description, j.ID)
		}
		return nil
	},
}

var cronDeleteCmd = &cobra.Command{
	Use:   "delete <job-id>",
	Short: "Permanently remove a job and its tasks (for test/placeholder jobs — use 'set-status error' to cancel real work instead)",
	Long: `Permanently deletes a job and all its tasks. This is for cleaning up
test or placeholder jobs, not for cancelling real in-progress work — deleting
throws away history, whereas 'spotusage cron set-status <task-id> error'
preserves the record while marking it stopped.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		jobID := args[0]

		client := apiclient.New(APIURL())
		var job apiclient.CronJob
		if err := client.Get(fmt.Sprintf("/api/cron/jobs/%s", jobID), &job); err != nil {
			return err
		}

		if err := client.Delete(fmt.Sprintf("/api/cron/jobs/%s", jobID), nil); err != nil {
			return err
		}

		fmt.Printf("Deleted job %s: %s\n", jobID, job.Description)
		return nil
	},
}

var cronStatusCmd = &cobra.Command{
	Use:   "status [job-id]",
	Short: "Show status of all jobs or a specific job and its tasks",
	RunE: func(cmd *cobra.Command, args []string) error {
		jsonOutput, _ := cmd.Flags().GetBool("json")
		showHistory, _ := cmd.Flags().GetBool("history")
		client := apiclient.New(APIURL())

		if len(args) == 0 {
			// List all jobs
			var jobs []apiclient.CronJob
			if err := client.Get("/api/cron/jobs", &jobs); err != nil {
				return err
			}

			if jsonOutput {
				json.NewEncoder(os.Stdout).Encode(jobs)
			} else {
				if len(jobs) == 0 {
					fmt.Println("No cron jobs.")
					return nil
				}
				fmt.Println("Cron Jobs (queue order):")
				for i, j := range jobs {
					fmt.Printf("  %d. [%s] %s (%s)\n", i+1, j.Status, j.Description, j.ID)
					fmt.Printf("    Progress: %d/%d tasks completed\n", j.CompletedTasks, j.TotalTasks)
					if j.ErrorMessage != "" {
						fmt.Printf("    Error: %s\n", j.ErrorMessage)
					}
				}
			}
		} else {
			// Get specific job + its tasks
			jobID := args[0]
			var job apiclient.CronJob
			if err := client.Get(fmt.Sprintf("/api/cron/jobs/%s", jobID), &job); err != nil {
				return err
			}

			// /tasks now returns only active/paused tasks — done/error
			// tasks are excluded from the default view (they'd otherwise
			// accumulate indefinitely on a long-running job) and live
			// separately at /tasks/history.
			var tasks []apiclient.CronTask
			if err := client.Get(fmt.Sprintf("/api/cron/jobs/%s/tasks", jobID), &tasks); err != nil {
				return err
			}

			var history []apiclient.CronTask
			if showHistory {
				if err := client.Get(fmt.Sprintf("/api/cron/jobs/%s/tasks/history", jobID), &history); err != nil {
					return err
				}
			}

			if jsonOutput {
				out := map[string]interface{}{
					"job":   job,
					"tasks": tasks,
				}
				if showHistory {
					out["history"] = history
				}
				json.NewEncoder(os.Stdout).Encode(out)
			} else {
				fmt.Printf("Job: %s\n", job.Description)
				fmt.Printf("  ID: %s\n", job.ID)
				fmt.Printf("  Status: %s\n", job.Status)
				fmt.Printf("  Progress: %d/%d tasks completed\n", job.CompletedTasks, job.TotalTasks)
				if job.ErrorMessage != "" {
					fmt.Printf("  Error: %s\n", job.ErrorMessage)
				}
				if len(tasks) == 0 {
					fmt.Println("\n  Tasks: (none active)")
				} else {
					fmt.Println("\n  Tasks:")
					for _, t := range tasks {
						fmt.Printf("    [%d] %s (%s)\n", t.SequenceNumber, t.Title, t.Status)
						if t.ResumeAt != nil {
							fmt.Printf("      Resume at: %s\n", t.ResumeAt.Format(time.RFC3339))
						}
						if t.AttentionNeeded {
							fmt.Println("      ⚠️  Needs attention")
						}
					}
				}
				if showHistory {
					fmt.Println("\n  History:")
					if len(history) == 0 {
						fmt.Println("    (none completed yet)")
					}
					for _, t := range history {
						fmt.Printf("    [%d] %s (%s)\n", t.SequenceNumber, t.Title, t.Status)
						if t.ErrorMessage != "" {
							fmt.Printf("      Error: %s\n", t.ErrorMessage)
						}
					}
				} else {
					fmt.Println("\n  (use --history to see completed tasks)")
				}
			}
		}

		return nil
	},
}

func init() {
	rootCmd.AddCommand(cronCmd)

	cronCmd.AddCommand(cronStartCmd)
	cronCmd.AddCommand(cronAddTaskCmd)
	cronCmd.AddCommand(cronSetStatusCmd)
	cronCmd.AddCommand(cronStatusCmd)
	cronCmd.AddCommand(cronReorderCmd)
	cronCmd.AddCommand(cronDeleteCmd)

	cronSetStatusCmd.Flags().String("resume-at", "", "Resume time (RFC3339 format)")
	cronSetStatusCmd.Flags().String("session-id", "", "Claude session ID for resuming")
	cronSetStatusCmd.Flags().String("error", "", "Error message if status is 'error'")

	cronStatusCmd.Flags().BoolP("json", "j", false, "Output as JSON")
	cronStatusCmd.Flags().Bool("history", false, "Also show completed (done/error) tasks for a specific job")
}
