package main

import (
	"bufio"
	"context"
	"fmt"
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
		sanitizePDF(ctx, w, outputChan, inputFileName, inputFilePath, outputDirectoryPath)
	})
	mainContent.Add(sanitizePDFButton)

	cmdOutputTextArea := widget.NewMultiLineEntry()
	cmdOutputTextArea.Disable()
	cmdOutputTextArea.SetMinRowsVisible(10)
	mainContent.Add(cmdOutputTextArea)

	go func() {
	loop:
		for {
			select {
			case output := <-outputChan:
				fyne.Do(func() {
					cmdOutputTextArea.SetText(cmdOutputTextArea.Text + "\n" + output)
				})
			case <-doneChan:
				break loop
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
	tempFilepath := fmt.Sprintf("%s/temp_%s_.ps", outputDirectoryPath, inputFileName)

	// 1. Convert to temp post script file, stripping of executable content.
	cmd := exec.CommandContext(
		ctx,
		"gs",
		"-sDEVICE=ps2write",
		"-dNOPAUSE",
		fmt.Sprintf("-sOUTPUTFILE=%s", tempFilepath),
		inputFilePath,
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		dialog.ShowError(err, window)
		return
	}

	err = cmd.Start()
	if err != nil {
		dialog.ShowError(err, window)
		return
	}

	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			outputChan <- scanner.Text()
		}
	}()

	err = cmd.Wait()
	if err != nil {
		dialog.ShowError(err, window)
		return
	}

	outputFilePath := fmt.Sprintf("%s/%s", outputDirectoryPath, inputFileName+"-sanitized.pdf")

	// 2. Convert to sanitized pdf version.
	cmd = exec.CommandContext(
		ctx,
		"gs",
		"-sDEVICE=pdfwrite",
		"-dNOPAUSE",
		fmt.Sprintf("-sOUTPUTFILE=%s", outputFilePath),
		tempFilepath,
	)

	stdout, err = cmd.StdoutPipe()
	if err != nil {
		dialog.ShowError(err, window)
		return
	}

	err = cmd.Start()
	if err != nil {
		dialog.ShowError(err, window)
		return
	}

	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			outputChan <- scanner.Text()
		}
	}()

	err = cmd.Wait()
	if err != nil {
		dialog.ShowError(err, window)
		return
	}

	// 3. Delete temp file.
	cmd = exec.CommandContext(
		ctx,
		"rm",
		tempFilepath,
	)

	stdout, err = cmd.StdoutPipe()
	if err != nil {
		dialog.ShowError(err, window)
		return
	}

	err = cmd.Start()
	if err != nil {
		dialog.ShowError(err, window)
		return
	}

	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			outputChan <- scanner.Text()
		}
	}()

	err = cmd.Wait()
	if err != nil {
		dialog.ShowError(err, window)
		return
	}

	outputChan <- "Done!"
}
