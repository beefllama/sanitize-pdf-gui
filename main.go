package main

import (
	"fmt"
	"log"
	"os/exec"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/widget"
)

func main() {
	a := app.New()
	w := a.NewWindow("PDF Sanitizer")

	outputChan := make(chan string)
	doneChan := make(chan struct{})

	mainContent := container.NewVBox()

	sanitizePDFButton := widget.NewButton("Sanitize PDF", func() {
		chooseInputFileAndOutputLocation(w, outputChan)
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
				fyne.DoAndWait(func() {
					cmdOutputTextArea.SetText(cmdOutputTextArea.Text + "\n" + output)
				})
			case <-doneChan:
				break loop
			}
		}
	}()

	w.SetContent(mainContent)
	w.ShowAndRun()

	doneChan <- struct{}{}
}

func chooseInputFileAndOutputLocation(window fyne.Window, outputChan chan<- string) {
	var inputFileName, inputFilePath, outputDirectoryPath string

	outputDirectoryDialog := dialog.NewFolderOpen(func(lu fyne.ListableURI, err error) {
		if lu == nil {
			return // nothing was selected
		}

		outputDirectoryPath = lu.Path()

		log.Println("inputFilePath", inputFilePath)
		log.Println("outputDirectoryPath", outputDirectoryPath)

		sanitizePDF(window, outputChan, inputFileName, inputFilePath, outputDirectoryPath)
	}, window)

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

		inputFileName = strings.TrimSuffix(reader.URI().Name(), ".pdf")
		inputFilePath = reader.URI().Path()

		outputDirectoryDialog.Show()
	}, window)
	inputFileDialog.SetFilter(storage.NewExtensionFileFilter([]string{".pdf"}))

	inputFileDialog.Show()
}

func sanitizePDF(window fyne.Window, outputChan chan<- string, inputFileName, inputFilePath, outputDirectoryPath string) {
	tempFilepath := fmt.Sprintf("%s/temp_%s_.ps", outputDirectoryPath, inputFileName)

	// 1. Convert to temp post script file, stripping of executable content.
	output, err := exec.Command(
		"gs",
		"-sDEVICE=ps2write",
		"-dNOPAUSE",
		fmt.Sprintf("-sOUTPUTFILE=%s", tempFilepath),
		inputFilePath,
	).CombinedOutput()
	if err != nil {
		dialog.ShowError(err, window)
		return
	}
	outputChan <- string(output)

	outputFilePath := fmt.Sprintf("%s/%s", outputDirectoryPath, inputFileName+"-sanitized.pdf")

	// 2. Convert to sanitized pdf version.
	output, err = exec.Command(
		"gs",
		"-sDEVICE=pdfwrite",
		"-dNOPAUSE",
		fmt.Sprintf("-sOUTPUTFILE=%s", outputFilePath),
		tempFilepath,
	).CombinedOutput()
	if err != nil {
		dialog.ShowError(err, window)
		return
	}
	outputChan <- string(output)

	// 3. Delete temp file.
	output, err = exec.Command(
		"rm",
		tempFilepath,
	).CombinedOutput()
	if err != nil {
		dialog.ShowError(err, window)
		return
	}
	outputChan <- string(output)

	outputChan <- "Done!"
}
