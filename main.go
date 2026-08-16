package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/widget"
	"github.com/beefllama/easy"
)

const clearSignal = "__CLEAR__"

var pageRe = regexp.MustCompile(`(?i)page\s+(\d+)`)

func main() {
	a := app.New()
	w := a.NewWindow("PDF Sanitizer")

	outputChan := make(chan string)
	doneChan := make(chan struct{})

	ctx, ctxCancelFunc := context.WithCancel(context.Background())

	var inputFileName, inputFilePath, outputDirectoryPath string

	mainContent := container.NewVBox()

	inputOutputLabel := widget.NewLabel("Input file: Unspecified\nOutput directory: Unspecified")
	mainContent.Add(inputOutputLabel)

	chooseFileButton := widget.NewButton("Choose file", func() {
		chooseInputFileAndOutputLocation(w, inputOutputLabel, &inputFileName, &inputFilePath, &outputDirectoryPath)
	})
	mainContent.Add(chooseFileButton)

	progressBar := widget.NewProgressBar()

	sanitizePDFButton := widget.NewButton("Sanitize PDF", func() {
		go sanitizePDF(ctx, w, outputChan, progressBar, inputFileName, inputFilePath, outputDirectoryPath)
	})
	mainContent.Add(sanitizePDFButton)
	mainContent.Add(progressBar)

	cmdOutputTextArea := widget.NewMultiLineEntry()
	cmdOutputTextArea.Disable()
	cmdOutputTextArea.SetMinRowsVisible(10)
	mainContent.Add(cmdOutputTextArea)

	go func() {
		for {
			select {
			case output := <-outputChan:
				fyne.Do(func() {
					if output == clearSignal {
						cmdOutputTextArea.SetText("")
					} else {
						cmdOutputTextArea.CursorRow = math.MaxInt
						cmdOutputTextArea.CursorColumn = math.MaxInt
						cmdOutputTextArea.Append("\n" + output)
					}
				})
			case <-doneChan:
				return
			}
		}
	}()

	w.SetOnClosed(func() {
		doneChan <- struct{}{}
		ctxCancelFunc()
	})

	w.SetContent(mainContent)
	w.ShowAndRun()
}

func chooseInputFileAndOutputLocation(window fyne.Window, inputOutputLabel *widget.Label, inputFileName, inputFilePath, outputDirectoryPath *string) {
	outputDirectoryDialog := dialog.NewFolderOpen(func(lu fyne.ListableURI, err error) {
		if lu == nil {
			return // nothing was selected
		}

		*outputDirectoryPath = lu.Path()

		inputOutputLabel.SetText(fmt.Sprintf(
			"Input file: %s\nOutput directory: %s",
			easy.Ternary(len(*inputFilePath) == 0, "Unspecified", *inputFilePath),
			easy.Ternary(len(*outputDirectoryPath) == 0, "Unspecified", *outputDirectoryPath),
		))
	}, window)
	outputDirectoryDialog.SetTitleText("Choose directory where to store sanitized PDF file")

	inputFileDialog := dialog.NewFileOpen(func(reader fyne.URIReadCloser, err error) {
		if err != nil {
			dialog.ShowError(err, window)
			return
		}

		if reader == nil {
			// no file was selected or user closed dialog window
			return
		}

		reader.Close() // no need to read file, all we care about is the file path

		*inputFileName = strings.TrimSuffix(reader.URI().Name(), ".pdf")
		*inputFilePath = reader.URI().Path()

		outputDirectoryDialog.Show()
	}, window)
	inputFileDialog.SetFilter(storage.NewExtensionFileFilter([]string{".pdf"}))
	inputFileDialog.SetTitleText("Choose PDF file to sanitize")

	inputFileDialog.Show()
}

func sanitizePDF(ctx context.Context, window fyne.Window, outputChan chan<- string, progressBar *widget.ProgressBar, inputFileName, inputFilePath, outputDirectoryPath string) {
	outputChan <- clearSignal

	fyne.Do(func() {
		progressBar.SetValue(0)
	})

	pageCount, err := getPageCount(inputFilePath)
	if err != nil {
		pageCount = 0
	}
	if pageCount > 0 {
		fyne.Do(func() {
			progressBar.SetValue(0.1)
		})
	}

	tempFilepath := fmt.Sprintf("%s/temp_%s_.ps", outputDirectoryPath, inputFileName)

	// 1. Convert to temp post script file, stripping of executable content.
	err = runCommand(
		ctx,
		outputChan,
		func(line string) {
			if pageCount == 0 {
				return
			}
			matches := pageRe.FindStringSubmatch(line)
			if matches == nil {
				return
			}
			n, err := strconv.Atoi(matches[1])
			if err != nil || n <= 0 {
				return
			}
			fyne.Do(func() {
				progressBar.SetValue(0.1 + float64(n)/float64(pageCount)*0.8)
			})
		},
		"gs",
		"-sDEVICE=ps2write",
		"-dNOPAUSE",
		fmt.Sprintf("-sOUTPUTFILE=%s", tempFilepath),
		inputFilePath,
	)
	if err != nil {
		showError(window, err)
		return
	}

	outputFilePath := fmt.Sprintf("%s/%s", outputDirectoryPath, inputFileName+"-sanitized.pdf")

	// 2. Convert to sanitized pdf version.
	err = runCommand(
		ctx,
		outputChan,
		func(line string) {
			if pageCount == 0 {
				return
			}
			matches := pageRe.FindStringSubmatch(line)
			if matches == nil {
				return
			}
			n, err := strconv.Atoi(matches[1])
			if err != nil || n <= 0 {
				return
			}
			fyne.Do(func() {
				progressBar.SetValue(0.9 + float64(n)/float64(pageCount)*0.1)
			})
		},
		"gs",
		"-sDEVICE=pdfwrite",
		"-dNOPAUSE",
		fmt.Sprintf("-sOUTPUTFILE=%s", outputFilePath),
		tempFilepath,
	)
	if err != nil {
		showError(window, err)
		return
	}

	// 3. Delete temp file.
	err = runCommand(
		ctx,
		outputChan,
		nil,
		"rm",
		tempFilepath,
	)
	if err != nil {
		showError(window, err)
		return
	}

	fyne.Do(func() {
		progressBar.SetValue(1.0)
	})

	outputChan <- "Done!"
}

func runCommand(ctx context.Context, outputChan chan<- string, progressFn func(string), name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)

	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw

	done := make(chan struct{})
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(pr)
		for scanner.Scan() {
			line := scanner.Text()
			if progressFn != nil {
				progressFn(line)
			}
			outputChan <- line
		}
		pr.Close()
	}()

	if err := cmd.Start(); err != nil {
		pw.Close()
		return err
	}

	err := cmd.Wait()
	pw.Close()
	<-done
	return err
}

func getPageCount(inputPath string) (int, error) {
	cmd := exec.Command("gs", "-q", "-dNOPAUSE", "-dBATCH", "-sDEVICE=bbox", inputPath)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return 0, err
	}
	count := 0
	scanner := bufio.NewScanner(&stderr)
	for scanner.Scan() {
		if strings.Contains(scanner.Text(), "%%BoundingBox") {
			count++
		}
	}
	return count, nil
}

func showError(window fyne.Window, err error) {
	fyne.Do(func() {
		dialog.ShowError(err, window)
	})
}
