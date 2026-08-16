package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math"
	"os/exec"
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

	sanitizePDFButton := widget.NewButton("Sanitize PDF", func() {
		go sanitizePDF(ctx, w, outputChan, inputFileName, inputFilePath, outputDirectoryPath)
	})
	mainContent.Add(sanitizePDFButton)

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

func sanitizePDF(ctx context.Context, window fyne.Window, outputChan chan<- string, inputFileName, inputFilePath, outputDirectoryPath string) {
	outputChan <- clearSignal

	tempFilepath := fmt.Sprintf("%s/temp_%s_.ps", outputDirectoryPath, inputFileName)

	// 1. Convert to temp post script file, stripping of executable content.
	err := runCommand(
		ctx,
		outputChan,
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
		"rm",
		tempFilepath,
	)
	if err != nil {
		showError(window, err)
		return
	}

	outputChan <- "Done!"
}

func runCommand(ctx context.Context, outputChan chan<- string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)

	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw

	done := make(chan struct{})
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(pr)
		for scanner.Scan() {
			outputChan <- scanner.Text()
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

func showError(window fyne.Window, err error) {
	fyne.Do(func() {
		dialog.ShowError(err, window)
	})
}
